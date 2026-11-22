package meta

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/omnichannel/omni-chan-v2/internal/channel"
	"github.com/omnichannel/omni-chan-v2/pkg/cryptoutil"
	metapkg "github.com/omnichannel/omni-chan-v2/pkg/meta"
	"github.com/omnichannel/omni-chan-v2/pkg/serviceerrors"
)

const templateSyncFreshness = 24 * time.Hour

type HealthChecks struct {
	Token        bool `json:"token"`
	WABA         bool `json:"waba,omitempty"`
	Phone        bool `json:"phone,omitempty"`
	TemplatesAPI bool `json:"templates_api,omitempty"`
	TemplateSync bool `json:"template_sync,omitempty"`
	Profile      bool `json:"profile,omitempty"`
}

type HealthResult struct {
	Healthy bool         `json:"healthy"`
	Checks  HealthChecks `json:"checks"`
}

// TemplateSyncChecker reports whether a channel has a recent successful template sync.
type TemplateSyncChecker interface {
	ChannelSyncFresh(ctx context.Context, channelID uuid.UUID) bool
}

type HealthService struct {
	authz       Authorizer
	meta        MetaClient
	instagram   *metapkg.Client
	channels    channel.Repository
	cipher      *cryptoutil.TokenCipher
	syncChecker TemplateSyncChecker
	log         *slog.Logger
}

func NewHealthService(meta MetaClient, instagram *metapkg.Client, channels channel.Repository, cipher *cryptoutil.TokenCipher, syncChecker TemplateSyncChecker, log *slog.Logger) *HealthService {
	if log == nil {
		log = slog.Default()
	}
	return &HealthService{meta: meta, instagram: instagram, channels: channels, cipher: cipher, syncChecker: syncChecker, log: log}
}

func (s *HealthService) CheckChannel(ctx context.Context, teamID, channelID uuid.UUID, role string) (*HealthResult, error) {
	if err := authorize(s.authz, role, permChannelView); err != nil {
		return nil, err
	}
	ch, err := s.channels.FindByID(ctx, teamID, channelID)
	if err != nil {
		return nil, serviceerrors.MapRepository(err)
	}

	result := &HealthResult{Checks: HealthChecks{}}

	token, ok := s.channelToken(ctx, channelID)
	if !ok {
		return result, nil
	}

	if ch.ChannelType == channel.TypeInstagram {
		return s.checkInstagramChannel(ctx, token, result)
	}

	if ch.WABAID == nil || ch.PhoneNumberID == nil {
		return result, nil
	}

	result.Checks.Token = s.meta.Ping(ctx, token) == nil
	if !result.Checks.Token {
		return result, nil
	}

	wabaID := strings.TrimSpace(*ch.WABAID)
	phoneID := strings.TrimSpace(*ch.PhoneNumberID)
	businessID := ""
	if ch.BusinessID != nil {
		businessID = strings.TrimSpace(*ch.BusinessID)
	}

	s.log.Info("channel_health_check",
		"channel_id", channelID.String(),
		"team_id", teamID.String(),
		"stored_waba_id", wabaID,
		"stored_business_id", businessID,
		"stored_phone_number_id", phoneID,
		"note", "health.checks.waba means GetWABA reachable — not Meta business_verification_status",
	)

	if _, err := s.meta.GetWABA(ctx, wabaID, token); err == nil {
		result.Checks.WABA = true
	} else {
		s.log.Warn("channel_health_waba_failed",
			"channel_id", channelID.String(),
			"requested_id_kind", "waba_id",
			"requested_id", wabaID,
			"error", err.Error(),
		)
	}
	if _, err := s.meta.GetPhoneNumber(ctx, phoneID, token); err == nil {
		result.Checks.Phone = true
	}
	if _, err := s.meta.ListTemplates(ctx, wabaID, token); err == nil {
		result.Checks.TemplatesAPI = true
	}
	if s.syncChecker != nil {
		result.Checks.TemplateSync = s.syncChecker.ChannelSyncFresh(ctx, channelID)
	}

	result.Healthy = result.Checks.Token &&
		result.Checks.WABA &&
		result.Checks.Phone &&
		result.Checks.TemplatesAPI &&
		result.Checks.TemplateSync
	return result, nil
}

func (s *HealthService) checkInstagramChannel(ctx context.Context, token string, result *HealthResult) (*HealthResult, error) {
	if s.instagram == nil {
		return result, nil
	}
	if _, err := s.instagram.GetInstagramUser(ctx, token); err == nil {
		result.Checks.Token = true
		result.Checks.Profile = true
	}
	result.Healthy = result.Checks.Token && result.Checks.Profile
	return result, nil
}

// SetAuthorizer enables permission checks (TEAM-04); without it the guarded methods deny.
func (s *HealthService) SetAuthorizer(a Authorizer) { s.authz = a }

// channelToken returns the channel's decrypted, unexpired Meta access token.
func (s *HealthService) channelToken(ctx context.Context, channelID uuid.UUID) (string, bool) {
	creds, err := s.channels.FindCredentials(ctx, channelID)
	if err != nil || s.cipher == nil {
		return "", false
	}
	token, err := s.cipher.Decrypt(creds.AccessTokenEnc)
	if err != nil || strings.TrimSpace(token) == "" {
		return "", false
	}
	if creds.TokenExpiresAt != nil && creds.TokenExpiresAt.Before(time.Now().UTC()) {
		return "", false
	}
	return token, true
}

// RefreshMessagingStatus asks Meta now whether the channel can send, stores and returns the channel.
func (s *HealthService) RefreshMessagingStatus(ctx context.Context, teamID, channelID uuid.UUID, role string) (*channel.Channel, error) {
	if err := authorize(s.authz, role, permChannelView); err != nil {
		return nil, err
	}
	ch, err := s.channels.FindByID(ctx, teamID, channelID)
	if err != nil {
		return nil, serviceerrors.MapRepository(err)
	}
	if err := s.SyncMessagingStatus(ctx, ch); err != nil {
		return nil, serviceerrors.NewValidation("channel", "Could not read the account status from Meta. Try again later or open WhatsApp Manager.")
	}
	return s.channels.FindByID(ctx, teamID, channelID)
}

// SyncMessagingStatus reads health_status for a WhatsApp channel and stores it.
func (s *HealthService) SyncMessagingStatus(ctx context.Context, ch *channel.Channel) error {
	if ch.ChannelType == channel.TypeInstagram || ch.WABAID == nil {
		return nil
	}
	token, ok := s.channelToken(ctx, ch.ID)
	if !ok {
		return fmt.Errorf("no usable access token for channel %s", ch.ID)
	}
	health, err := s.meta.GetWABAHealthStatus(ctx, strings.TrimSpace(*ch.WABAID), token)
	if err != nil {
		return err
	}
	status, reason := messagingStatusFromHealth(health)
	return s.channels.UpdateMessagingStatus(ctx, ch.ID, status, reason)
}

// messagingStatusFromHealth maps Meta health_status to our status plus the first blocking error.
func messagingStatusFromHealth(h *metapkg.WABAHealthStatus) (channel.MessagingStatus, string) {
	status := channel.MessagingAvailable
	switch strings.ToUpper(strings.TrimSpace(h.CanSendMessage)) {
	case "BLOCKED":
		status = channel.MessagingBlocked
	case "LIMITED":
		status = channel.MessagingLimited
	}
	if status == channel.MessagingAvailable {
		return status, ""
	}
	for _, e := range h.Entities {
		if strings.EqualFold(e.CanSendMessage, "AVAILABLE") || len(e.Errors) == 0 {
			continue
		}
		err := e.Errors[0]
		reason := strings.TrimSpace(err.ErrorDescription + " " + err.PossibleSolution)
		if err.ErrorCode != 0 {
			reason = fmt.Sprintf("%s (Meta %d)", reason, err.ErrorCode)
		}
		return status, reason
	}
	if status == channel.MessagingBlocked {
		return status, "Meta is not allowing this WhatsApp account to send messages. Check Account quality in WhatsApp Manager."
	}
	return status, "Meta is limiting messages from this WhatsApp account. Check Account quality in WhatsApp Manager."
}
