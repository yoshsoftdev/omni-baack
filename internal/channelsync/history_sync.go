package channelsync

import (
	"errors"
	"time"

	metapkg "github.com/omnichannel/omni-chan-v2/pkg/meta"
)

// Meta lets a coexistence number import its WhatsApp Business app chat history once,
// within 24 hours of onboarding. Everything here keeps that single shot from being wasted
// and tells the user, in plain words, what happened.
const historySyncWindow = 24 * time.Hour

const (
	historySyncWaitingReason = "Meta is sending your chat history. This can take from a few minutes up to a few hours. New messages keep arriving normally in the meantime."
	historySyncAlreadyAsked  = "Chat history was already requested from Meta for this number. Meta allows this only once per connection, so it cannot be requested again."
	historySyncWindowClosed  = "Chat history can no longer be imported: Meta only allows it within 24 hours after the number is connected. New messages still arrive normally. To try again, remove this channel, disconnect Omni-Chan in the WhatsApp Business app (Settings > Account > Business Platform), then connect the number again."
	historySyncNeverArrived  = "Meta accepted the chat history request but never sent any chats. This usually means the WhatsApp Business app had no history to share or the owner declined sharing it on the phone. New messages still arrive normally."
	historySyncDeclined      = "The chat history was not shared: the owner declined it in the WhatsApp Business app, or there was nothing to share. New messages still arrive normally."
)

// historySyncBlocked returns why a new history request must not be sent, or "".
func historySyncBlocked(state *State, connectedAt *time.Time, now time.Time) string {
	if state.HistorySyncRequestID != nil {
		if state.ConversationsStatus == SyncInProgress {
			return historySyncWaitingReason
		}
		return historySyncAlreadyAsked
	}
	if connectedAt != nil && now.Sub(*connectedAt) > historySyncWindow {
		return historySyncWindowClosed
	}
	return ""
}

// historySyncErrorReason turns a failed request into advice. Transient failures say "try again"
// because Meta never saw the request, so the one shot is still available.
func historySyncErrorReason(err error) string {
	var apiErr *metapkg.APIError
	switch {
	case err == nil:
		return "Meta did not confirm the chat history request. Please try again in a few minutes."
	case metapkg.IsInvalidToken(err):
		return "Meta rejected Omni-Chan's access for this number. Click \"Check Permissions\" to reconnect with Meta, then try again."
	case metapkg.IsRateLimited(err), !errors.As(err, &apiErr), apiErr.StatusCode >= 500:
		return "Could not reach Meta right now. Please try again in a few minutes — you still have until 24 hours after connecting."
	default:
		return "Meta refused to share the chat history for this number (it may have been requested already, or the number was not connected through the WhatsApp Business app). New messages still arrive normally."
	}
}

// settleStaleHistorySync ends a wait that Meta never finished, so the UI does not spin forever.
func settleStaleHistorySync(state *State, now time.Time) bool {
	if state.ConversationsStatus != SyncInProgress || state.HistorySyncRequestID == nil {
		return false
	}
	if state.ConversationsLastSyncAt == nil || now.Sub(*state.ConversationsLastSyncAt) < historySyncWindow {
		return false
	}
	if state.ConversationsImported > 0 {
		state.ConversationsStatus = SyncCompleted
		state.ConversationsReason = nil
		return true
	}
	reason := historySyncNeverArrived
	state.ConversationsStatus = SyncFailed
	state.ConversationsReason = &reason
	return true
}

func conversationResult(state *State) *ConversationSyncResult {
	return &ConversationSyncResult{
		Status:   state.ConversationsStatus,
		Imported: state.ConversationsImported,
		Reason:   state.ConversationsReason,
	}
}
