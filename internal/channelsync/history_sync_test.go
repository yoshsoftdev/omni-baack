package channelsync

import (
	"errors"
	"testing"
	"time"

	metapkg "github.com/omnichannel/omni-chan-v2/pkg/meta"
)

func TestHistorySyncBlocked(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-time.Hour)
	old := now.Add(-25 * time.Hour)
	req := "r1"

	if got := historySyncBlocked(&State{}, &fresh, now); got != "" {
		t.Fatalf("fresh connection must allow the request, got %q", got)
	}
	if got := historySyncBlocked(&State{}, &old, now); got != historySyncWindowClosed {
		t.Fatalf("expected window closed, got %q", got)
	}
	if got := historySyncBlocked(&State{HistorySyncRequestID: &req, ConversationsStatus: SyncInProgress}, &fresh, now); got != historySyncWaitingReason {
		t.Fatalf("expected waiting, got %q", got)
	}
	if got := historySyncBlocked(&State{HistorySyncRequestID: &req, ConversationsStatus: SyncFailed}, &fresh, now); got != historySyncAlreadyAsked {
		t.Fatalf("a used request must never be repeated, got %q", got)
	}
}

func TestHistorySyncErrorReasonRetryable(t *testing.T) {
	transient := []error{errors.New("dial tcp: timeout"), metapkg.NewAPIError(503, "{}"), metapkg.NewAPIError(400, `{"error":{"code":4}}`)}
	for _, err := range transient {
		if got := historySyncErrorReason(err); got[:5] != "Could" {
			t.Fatalf("%v should be retryable, got %q", err, got)
		}
	}
	if got := historySyncErrorReason(metapkg.NewAPIError(400, `{"error":{"code":100}}`)); got[:4] != "Meta" {
		t.Fatalf("4xx should be final, got %q", got)
	}
}

func TestSettleStaleHistorySync(t *testing.T) {
	now := time.Now()
	stale := now.Add(-25 * time.Hour)
	req := "r1"
	s := &State{HistorySyncRequestID: &req, ConversationsStatus: SyncInProgress, ConversationsLastSyncAt: &stale}
	if !settleStaleHistorySync(s, now) || s.ConversationsStatus != SyncFailed || s.ConversationsReason == nil {
		t.Fatalf("stale empty wait must fail with a reason: %+v", s)
	}
	s = &State{HistorySyncRequestID: &req, ConversationsStatus: SyncInProgress, ConversationsLastSyncAt: &stale, ConversationsImported: 3}
	if !settleStaleHistorySync(s, now) || s.ConversationsStatus != SyncCompleted {
		t.Fatalf("stale wait with imports must complete: %+v", s)
	}
	recent := now.Add(-time.Hour)
	s = &State{HistorySyncRequestID: &req, ConversationsStatus: SyncInProgress, ConversationsLastSyncAt: &recent}
	if settleStaleHistorySync(s, now) {
		t.Fatal("recent wait must stay in progress")
	}
}
