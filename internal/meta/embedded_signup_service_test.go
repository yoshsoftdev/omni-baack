package meta_test

import (
	"github.com/omnichannel/omni-chan-v2/pkg/serviceerrors"
	"strings"

	"errors"

	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/omnichannel/omni-chan-v2/internal/channel"
	"github.com/omnichannel/omni-chan-v2/internal/config"
	metasvc "github.com/omnichannel/omni-chan-v2/internal/meta"
	"github.com/omnichannel/omni-chan-v2/pkg/cryptoutil"
	metapkg "github.com/omnichannel/omni-chan-v2/pkg/meta"
	"github.com/omnichannel/omni-chan-v2/pkg/repository"
)

type memorySessionRepo struct {
	mu       sync.RWMutex
	sessions map[uuid.UUID]*metasvc.EmbeddedSignupSession
	byState  map[string]uuid.UUID
	byHash   map[string]uuid.UUID
}

func newMemorySessionRepo() *memorySessionRepo {
	return &memorySessionRepo{
		sessions: make(map[uuid.UUID]*metasvc.EmbeddedSignupSession),
		byState:  make(map[string]uuid.UUID),
		byHash:   make(map[string]uuid.UUID),
	}
}

func (r *memorySessionRepo) Create(_ context.Context, session *metasvc.EmbeddedSignupSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *session
	r.sessions[session.ID] = &cp
	r.byState[session.OAuthState] = session.ID
	if session.OAuthCodeHash != nil {
		r.byHash[session.TeamID.String()+":"+*session.OAuthCodeHash] = session.ID
	}
	return nil
}

func (r *memorySessionRepo) FindByID(_ context.Context, teamID, id uuid.UUID) (*metasvc.EmbeddedSignupSession, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sessions[id]
	if !ok || s.TeamID != teamID {
		return nil, repository.ErrNotFound
	}
	cp := *s
	return &cp, nil
}

func (r *memorySessionRepo) FindByOAuthState(_ context.Context, teamID uuid.UUID, oauthState string) (*metasvc.EmbeddedSignupSession, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.byState[oauthState]
	if !ok {
		return nil, repository.ErrNotFound
	}
	s := r.sessions[id]
	if s.TeamID != teamID {
		return nil, repository.ErrNotFound
	}
	cp := *s
	return &cp, nil
}

func (r *memorySessionRepo) FindByOAuthCodeHash(_ context.Context, teamID uuid.UUID, codeHash string) (*metasvc.EmbeddedSignupSession, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.byHash[teamID.String()+":"+codeHash]
	if !ok {
		return nil, repository.ErrNotFound
	}
	cp := *r.sessions[id]
	return &cp, nil
}

func (r *memorySessionRepo) Update(_ context.Context, session *metasvc.EmbeddedSignupSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.sessions[session.ID]; !ok {
		return repository.ErrNotFound
	}
	cp := *session
	r.sessions[session.ID] = &cp
	if session.OAuthCodeHash != nil {
		r.byHash[session.TeamID.String()+":"+*session.OAuthCodeHash] = session.ID
	}
	return nil
}

type signupChannelRepo struct {
	ch       *channel.Channel
	channels map[uuid.UUID]*channel.Channel
	creds    *channel.Credentials
	ob       *channel.Onboarding
	byPhone  *channel.Channel // what FindByPhoneNumberID returns (any team)
}

func (s *signupChannelRepo) Create(_ context.Context, ch *channel.Channel) error {
	if s.channels == nil {
		s.channels = make(map[uuid.UUID]*channel.Channel)
	}
	cp := *ch
	s.channels[ch.ID] = &cp
	s.ch = &cp
	return nil
}
func (s *signupChannelRepo) FindByID(_ context.Context, teamID, id uuid.UUID) (*channel.Channel, error) {
	if s.channels != nil {
		if ch, ok := s.channels[id]; ok && ch.TeamID == teamID {
			cp := *ch
			return &cp, nil
		}
	}
	if s.ch != nil && s.ch.TeamID == teamID && s.ch.ID == id {
		cp := *s.ch
		return &cp, nil
	}
	return nil, repository.ErrNotFound
}
func (s *signupChannelRepo) List(context.Context, uuid.UUID, channel.ListFilter, repository.PageParams) (repository.Page[channel.Channel], error) {
	return repository.Page[channel.Channel]{}, nil
}
func (s *signupChannelRepo) Update(_ context.Context, ch *channel.Channel) error {
	if s.channels == nil {
		s.channels = make(map[uuid.UUID]*channel.Channel)
	}
	cp := *ch
	s.channels[ch.ID] = &cp
	s.ch = &cp
	return nil
}
func (s *signupChannelRepo) SoftDelete(_ context.Context, teamID, id uuid.UUID) error {
	if s.channels != nil {
		delete(s.channels, id)
	}
	if s.ch != nil && s.ch.ID == id && s.ch.TeamID == teamID {
		s.ch = nil
	}
	return nil
}
func (s *signupChannelRepo) CountByTeam(context.Context, uuid.UUID) (int64, error) { return 0, nil }
func (s *signupChannelRepo) UpsertCredentials(_ context.Context, cred *channel.Credentials) error {
	s.creds = cred
	return nil
}
func (s *signupChannelRepo) FindCredentials(context.Context, uuid.UUID) (*channel.Credentials, error) {
	return s.creds, nil
}
func (s *signupChannelRepo) DeleteCredentials(_ context.Context, channelID uuid.UUID) error {
	if s.creds != nil && s.creds.ChannelID == channelID {
		s.creds = nil
	}
	return nil
}
func (s *signupChannelRepo) UpsertOnboarding(_ context.Context, ob *channel.Onboarding) error {
	s.ob = ob
	return nil
}
func (s *signupChannelRepo) FindOnboarding(context.Context, uuid.UUID) (*channel.Onboarding, error) {
	return s.ob, nil
}
func (s *signupChannelRepo) CountMetaReady(context.Context, uuid.UUID) (int64, error) { return 0, nil }
func (s *signupChannelRepo) FindByPhoneNumberID(context.Context, string) (*channel.Channel, error) {
	if s.byPhone != nil {
		return s.byPhone, nil
	}
	return nil, repository.ErrNotFound
}
func (s *signupChannelRepo) FindByWABAID(context.Context, string) (*channel.Channel, error) {
	return nil, repository.ErrNotFound
}
func (s *signupChannelRepo) FindByIGUserID(context.Context, uuid.UUID, string) (*channel.Channel, error) {
	return nil, repository.ErrNotFound
}
func (s *signupChannelRepo) FindByIGUserIDGlobal(context.Context, string) (*channel.Channel, error) {
	return nil, repository.ErrNotFound
}
func (s *signupChannelRepo) FindConnectedByType(context.Context, uuid.UUID, channel.ChannelType) (*channel.Channel, error) {
	return nil, repository.ErrNotFound
}
func (s *signupChannelRepo) UpdateHealthMetadata(context.Context, uuid.UUID, []byte) error {
	return nil
}

type mockMetaClient struct {
	exchange  func(code string) (*metapkg.TokenResponse, error)
	subscribe func(wabaID string) error
	business  func(businessID string) error
	phoneNums []metasvc.PhoneNumber
}

func (m *mockMetaClient) VerifyWebhook(string, string, string, string) (string, error) {
	return "", nil
}
func (m *mockMetaClient) ListTemplates(context.Context, string, string) ([]metasvc.MessageTemplate, error) {
	return nil, nil
}
func (m *mockMetaClient) GetPhoneNumbers(context.Context, string, string) ([]metasvc.PhoneNumber, error) {
	if len(m.phoneNums) > 0 {
		return m.phoneNums, nil
	}
	return []metasvc.PhoneNumber{{ID: "phone-1", DisplayPhoneNumber: "+123"}}, nil
}
func (m *mockMetaClient) GetPhoneNumber(context.Context, string, string) (*metasvc.PhoneNumber, error) {
	return &metasvc.PhoneNumber{ID: "phone-1", DisplayPhoneNumber: "+123"}, nil
}
func (m *mockMetaClient) GetWABA(context.Context, string, string) (*metasvc.WABA, error) {
	return nil, nil
}
func (m *mockMetaClient) GetWABAPrimaryFunding(context.Context, string, string) (string, error) {
	return "", nil
}
func (m *mockMetaClient) GetWABAHealthStatus(context.Context, string, string) (*metapkg.WABAHealthStatus, error) {
	return &metapkg.WABAHealthStatus{CanSendMessage: "AVAILABLE"}, nil
}
func (m *mockMetaClient) GetBusiness(_ context.Context, businessID, _ string) (*metasvc.Business, error) {
	if m.business != nil {
		if err := m.business(businessID); err != nil {
			return nil, err
		}
	}
	return &metasvc.Business{ID: businessID}, nil
}
func (m *mockMetaClient) Ping(context.Context, string) error { return nil }
func (s *signupChannelRepo) UpdateMessagingStatus(context.Context, uuid.UUID, channel.MessagingStatus, string) error { return nil }
func (m *mockMetaClient) ExchangeEmbeddedCode(_ context.Context, _, _, code string) (*metasvc.TokenResponse, error) {
	if m.exchange != nil {
		return m.exchange(code)
	}
	return &metasvc.TokenResponse{AccessToken: "token", ExpiresIn: 3600}, nil
}
func (m *mockMetaClient) SubscribeAppToWABA(_ context.Context, wabaID, _ string) error {
	if m.subscribe != nil {
		return m.subscribe(wabaID)
	}
	return nil
}

type readinessSpy struct {
	called bool
}

func (r *readinessSpy) RefreshReadinessInternal(context.Context, uuid.UUID) error {
	r.called = true
	return nil
}

func newTestSignupService(meta *mockMetaClient, chRepo *signupChannelRepo, sessions *memorySessionRepo) *metasvc.EmbeddedSignupService {
	cipher, _ := cryptoutil.NewTokenCipherFromBase64("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	svc := metasvc.NewEmbeddedSignupService(meta, chRepo, sessions, cipher, config.MetaConfig{
		AppID: "app", AppSecret: "secret", ConfigID: "cfg",
	}, &readinessSpy{}, nil)
	svc.SetAuthorizer(allowAll{})
	return svc
}

// allowAll grants every permission; RBAC itself is tested in TestEmbeddedSignupRequiresChannelManage.
type allowAll struct{}

func (allowAll) Require(string, string) bool { return true }

// rolePerms grants only the listed codes, like rbac.Service for one role.
type rolePerms map[string]bool

func (r rolePerms) Require(_ string, code string) bool { return r[code] }

func TestEmbeddedSignupDeferredChannelCreate(t *testing.T) {
	teamID := uuid.New()
	userID := uuid.New()
	chRepo := &signupChannelRepo{}
	sessions := newMemorySessionRepo()
	spy := &readinessSpy{}
	cipher, _ := cryptoutil.NewTokenCipherFromBase64("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	meta := &mockMetaClient{phoneNums: []metasvc.PhoneNumber{{ID: "phone-1", DisplayPhoneNumber: "+123"}}}
	svc := metasvc.NewEmbeddedSignupService(meta, chRepo, sessions, cipher, config.MetaConfig{
		AppID: "app", AppSecret: "secret", ConfigID: "cfg",
	}, spy, nil)
	svc.SetAuthorizer(allowAll{})

	start, err := svc.StartTeamEmbeddedSignup(context.Background(), teamID, userID, "owner")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(sessions.sessions) != 0 {
		t.Fatal("start must not persist signup session before complete")
	}
	if chRepo.ch != nil || len(chRepo.channels) > 0 {
		t.Fatal("start must not create channel before complete")
	}

	result, err := svc.CompleteTeamEmbeddedSignup(context.Background(), teamID, userID, "owner", start.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "auth-code", OAuthState: start.OAuthState, BusinessID: "biz-1", WABAID: "waba-1", PhoneNumberID: "phone-1",
	})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if result.Status != string(channel.StatusConnected) || chRepo.ch == nil {
		t.Fatalf("channel not provisioned: %+v", chRepo.ch)
	}
	if chRepo.ch.TeamID != teamID {
		t.Fatal("channel must belong to authenticated team")
	}
	if chRepo.ob == nil || chRepo.ob.Status != channel.OnboardingCompleted {
		t.Fatal("onboarding not completed")
	}
	if chRepo.creds == nil {
		t.Fatal("credentials not stored")
	}
	if !spy.called {
		t.Fatal("readiness not refreshed")
	}
}

func TestEmbeddedSignupOAuthFailureNoPersist(t *testing.T) {
	teamID := uuid.New()
	userID := uuid.New()
	chRepo := &signupChannelRepo{}
	meta := &mockMetaClient{exchange: func(string) (*metapkg.TokenResponse, error) {
		return nil, metapkg.NewAPIError(400, `{"error":{"message":"Invalid authorization code"}}`)
	}}
	svc := newTestSignupService(meta, chRepo, newMemorySessionRepo())
	start, _ := svc.StartTeamEmbeddedSignup(context.Background(), teamID, userID, "owner")
	_, err := svc.CompleteTeamEmbeddedSignup(context.Background(), teamID, userID, "owner", start.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "bad", OAuthState: start.OAuthState, WABAID: "waba", PhoneNumberID: "phone-1",
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if chRepo.ch != nil || chRepo.creds != nil || chRepo.ob != nil {
		t.Fatal("oauth failure must not persist channel data")
	}
}

func TestEmbeddedSignupSubscriptionFailureStillPersistsCredentials(t *testing.T) {
	teamID := uuid.New()
	userID := uuid.New()
	chRepo := &signupChannelRepo{}
	meta := &mockMetaClient{
		phoneNums: []metasvc.PhoneNumber{{ID: "phone-1"}},
		subscribe: func(string) error { return metapkg.NewAPIError(400, `{"error":{"message":"fail"}}`) },
	}
	svc := newTestSignupService(meta, chRepo, newMemorySessionRepo())
	start, _ := svc.StartTeamEmbeddedSignup(context.Background(), teamID, userID, "owner")
	result, err := svc.CompleteTeamEmbeddedSignup(context.Background(), teamID, userID, "owner", start.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "code", OAuthState: start.OAuthState, WABAID: "waba", PhoneNumberID: "phone-1",
	})
	if err != nil {
		t.Fatalf("expected success with persisted credentials: %v", err)
	}
	if result.Status != string(channel.StatusConnected) || chRepo.ch == nil {
		t.Fatal("channel must be provisioned when subscribe fails after token persistence")
	}
	if chRepo.creds == nil {
		t.Fatal("credentials must be stored even when subscribe fails")
	}
	if chRepo.ob == nil || chRepo.ob.Status != channel.OnboardingCompleted {
		t.Fatal("onboarding must be completed even when subscribe fails")
	}
}

func TestEmbeddedSignupOAuthSuccessReauth(t *testing.T) {
	teamID := uuid.New()
	channelID := uuid.New()
	chRepo := &signupChannelRepo{ch: &channel.Channel{ID: channelID, TeamID: teamID, Status: channel.StatusDisconnected}}
	sessions := newMemorySessionRepo()
	spy := &readinessSpy{}
	cipher, _ := cryptoutil.NewTokenCipherFromBase64("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	svc := metasvc.NewEmbeddedSignupService(&mockMetaClient{}, chRepo, sessions, cipher, config.MetaConfig{
		AppID: "app", AppSecret: "secret", ConfigID: "cfg",
	}, spy, nil)
	svc.SetAuthorizer(allowAll{})

	start, err := svc.StartEmbeddedSignup(context.Background(), teamID, channelID, "owner")
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	result, err := svc.CompleteEmbeddedSignup(context.Background(), teamID, channelID, "owner", start.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "auth-code", OAuthState: start.OAuthState, BusinessID: "biz-1", WABAID: "waba-1", PhoneNumberID: "phone-1",
	})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if result.Status != string(channel.StatusConnected) || chRepo.ch.BusinessID == nil || *chRepo.ch.BusinessID != "biz-1" {
		t.Fatalf("channel not provisioned: %+v", chRepo.ch)
	}
	if !spy.called {
		t.Fatal("readiness not refreshed")
	}
}

func TestEmbeddedSignupExpiredCode(t *testing.T) {
	meta := &mockMetaClient{exchange: func(string) (*metapkg.TokenResponse, error) {
		return nil, metapkg.NewAPIError(400, `{"error":{"message":"Session has expired"}}`)
	}}
	teamID := uuid.New()
	userID := uuid.New()
	svc := newTestSignupService(meta, &signupChannelRepo{}, newMemorySessionRepo())
	start, _ := svc.StartTeamEmbeddedSignup(context.Background(), teamID, userID, "owner")
	_, err := svc.CompleteTeamEmbeddedSignup(context.Background(), teamID, userID, "owner", start.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "expired", OAuthState: start.OAuthState, WABAID: "waba", PhoneNumberID: "phone-1",
	})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestEmbeddedSignupCrossTeamAccess(t *testing.T) {
	teamID := uuid.New()
	otherTeam := uuid.New()
	userID := uuid.New()
	svc := newTestSignupService(&mockMetaClient{}, &signupChannelRepo{}, newMemorySessionRepo())
	start, _ := svc.StartTeamEmbeddedSignup(context.Background(), teamID, userID, "owner")
	_, err := svc.CompleteTeamEmbeddedSignup(context.Background(), otherTeam, userID, "owner", start.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "code", OAuthState: start.OAuthState, WABAID: "waba", PhoneNumberID: "phone-1",
	})
	if err == nil {
		t.Fatal("expected not found/forbidden")
	}
}

func TestEmbeddedSignupReplayAttack(t *testing.T) {
	teamID := uuid.New()
	userID := uuid.New()
	chRepo := &signupChannelRepo{}
	meta := &mockMetaClient{phoneNums: []metasvc.PhoneNumber{{ID: "phone-1"}}}
	svc := newTestSignupService(meta, chRepo, newMemorySessionRepo())
	start1, _ := svc.StartTeamEmbeddedSignup(context.Background(), teamID, userID, "owner")
	_, err := svc.CompleteTeamEmbeddedSignup(context.Background(), teamID, userID, "owner", start1.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "same-code", OAuthState: start1.OAuthState, WABAID: "waba", PhoneNumberID: "phone-1",
	})
	if err != nil {
		t.Fatalf("first complete: %v", err)
	}
	start2, _ := svc.StartTeamEmbeddedSignup(context.Background(), teamID, userID, "owner")
	_, err = svc.CompleteTeamEmbeddedSignup(context.Background(), teamID, userID, "owner", start2.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "same-code", OAuthState: start2.OAuthState, WABAID: "waba", PhoneNumberID: "phone-1",
	})
	if err == nil {
		t.Fatal("expected replay error")
	}
}

func TestEmbeddedSignupSessionExpiration(t *testing.T) {
	teamID := uuid.New()
	channelID := uuid.New()
	sessions := newMemorySessionRepo()
	svc := newTestSignupService(&mockMetaClient{}, &signupChannelRepo{ch: &channel.Channel{ID: channelID, TeamID: teamID}}, sessions)
	start, _ := svc.StartEmbeddedSignup(context.Background(), teamID, channelID, "owner")
	id, _ := uuid.Parse(start.SessionID)
	sessions.mu.Lock()
	sessions.sessions[id].ExpiresAt = time.Now().UTC().Add(-time.Minute)
	sessions.mu.Unlock()
	_, err := svc.CompleteEmbeddedSignup(context.Background(), teamID, channelID, "owner", start.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "code", OAuthState: start.OAuthState, WABAID: "waba", PhoneNumberID: "phone-1",
	})
	if err == nil {
		t.Fatal("expected expired session error")
	}
}

// TEAM-04: connecting a number needs device.manage; an agent (device.view only) is refused
// before any session is created.
func TestEmbeddedSignupRequiresChannelManage(t *testing.T) {
	sessions := newMemorySessionRepo()
	svc := newTestSignupService(&mockMetaClient{}, &signupChannelRepo{}, sessions)
	svc.SetAuthorizer(rolePerms{"device.view": true})

	_, err := svc.StartTeamEmbeddedSignup(context.Background(), uuid.New(), uuid.New(), "agent")
	if !errors.Is(err, serviceerrors.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}

	unset := newTestSignupService(&mockMetaClient{}, &signupChannelRepo{}, sessions)
	unset.SetAuthorizer(nil)
	if _, err := unset.StartTeamEmbeddedSignup(context.Background(), uuid.New(), uuid.New(), "owner"); !errors.Is(err, serviceerrors.ErrForbidden) {
		t.Fatalf("without an authorizer the check must fail closed, got %v", err)
	}
}

func completeSignup(t *testing.T, chRepo *signupChannelRepo, teamID uuid.UUID) error {
	t.Helper()
	meta := &mockMetaClient{phoneNums: []metasvc.PhoneNumber{{ID: "phone-1", DisplayPhoneNumber: "+123"}}}
	svc := newTestSignupService(meta, chRepo, newMemorySessionRepo())
	userID := uuid.New()
	start, err := svc.StartTeamEmbeddedSignup(context.Background(), teamID, userID, "owner")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	_, err = svc.CompleteTeamEmbeddedSignup(context.Background(), teamID, userID, "owner", start.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "code-" + uuid.NewString(), OAuthState: start.OAuthState, WABAID: "waba-1", PhoneNumberID: "phone-1",
	})
	return err
}

func TestEmbeddedSignupRefusesNumberOfAnotherTeam(t *testing.T) {
	phone := "phone-1"
	chRepo := &signupChannelRepo{byPhone: &channel.Channel{ID: uuid.New(), TeamID: uuid.New(), PhoneNumberID: &phone}}
	err := completeSignup(t, chRepo, uuid.New())
	if err == nil || !strings.Contains(err.Error(), "another Omni-Chan workspace") {
		t.Fatalf("a number owned by another workspace must be refused, got %v", err)
	}
	if len(chRepo.channels) != 0 || chRepo.creds != nil {
		t.Fatal("refused signup must not persist anything")
	}
}

func TestEmbeddedSignupRetryReusesTeamChannel(t *testing.T) {
	teamID := uuid.New()
	phone := "phone-1"
	prior := &channel.Channel{ID: uuid.New(), TeamID: teamID, PhoneNumberID: &phone}
	chRepo := &signupChannelRepo{byPhone: prior}
	if err := completeSignup(t, chRepo, teamID); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if _, ok := chRepo.channels[prior.ID]; !ok || len(chRepo.channels) != 1 {
		t.Fatal("retry must reconnect the existing channel, not create a duplicate")
	}
	if chRepo.creds == nil || chRepo.creds.ChannelID != prior.ID {
		t.Fatal("credentials must land on the existing channel")
	}
}

// A signup token without business_management cannot read the business node; signup must still connect.
func TestEmbeddedSignupUnreadableBusinessStillConnects(t *testing.T) {
	teamID := uuid.New()
	channelID := uuid.New()
	chRepo := &signupChannelRepo{ch: &channel.Channel{ID: channelID, TeamID: teamID, Status: channel.StatusDisconnected}}
	cipher, _ := cryptoutil.NewTokenCipherFromBase64("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	meta := &mockMetaClient{business: func(string) error { return errors.New("(#100) Missing Permission") }}
	svc := metasvc.NewEmbeddedSignupService(meta, chRepo, newMemorySessionRepo(), cipher, config.MetaConfig{
		AppID: "app", AppSecret: "secret", ConfigID: "cfg",
	}, &readinessSpy{}, nil)
	svc.SetAuthorizer(allowAll{})

	start, err := svc.StartEmbeddedSignup(context.Background(), teamID, channelID, "owner")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	result, err := svc.CompleteEmbeddedSignup(context.Background(), teamID, channelID, "owner", start.SessionID, metasvc.CompleteEmbeddedSignupInput{
		Code: "auth-code", OAuthState: start.OAuthState, BusinessID: "biz-x", WABAID: "waba-1", PhoneNumberID: "phone-1",
	})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if result.Status != string(channel.StatusConnected) {
		t.Fatalf("status = %s, want connected", result.Status)
	}
	if chRepo.ch.BusinessID != nil {
		t.Fatalf("unverified business_id stored: %q", *chRepo.ch.BusinessID)
	}
}
