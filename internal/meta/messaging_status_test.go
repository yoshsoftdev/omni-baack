package meta

import (
	"strings"
	"testing"

	"github.com/omnichannel/omni-chan-v2/internal/channel"
	metapkg "github.com/omnichannel/omni-chan-v2/pkg/meta"
)

func TestMessagingStatusFromHealth(t *testing.T) {
	blocked := &metapkg.WABAHealthStatus{
		CanSendMessage: "BLOCKED",
		Entities: []metapkg.WABAHealthEntity{
			{EntityType: "PHONE_NUMBER", CanSendMessage: "AVAILABLE"},
			{EntityType: "WABA", CanSendMessage: "BLOCKED", Errors: []metapkg.WABAHealthError{
				{ErrorCode: 141010, ErrorDescription: "The WhatsApp Business Account has been restricted.", PossibleSolution: "Request a review in Business Support Home."},
			}},
		},
	}
	status, reason := messagingStatusFromHealth(blocked)
	if status != channel.MessagingBlocked || !strings.Contains(reason, "restricted") || !strings.Contains(reason, "Business Support Home") || !strings.HasSuffix(reason, "(Meta 141010)") {
		t.Fatalf("blocked: got %q %q", status, reason)
	}

	if status, reason := messagingStatusFromHealth(&metapkg.WABAHealthStatus{CanSendMessage: "LIMITED"}); status != channel.MessagingLimited || reason == "" {
		t.Fatalf("limited without errors: got %q %q", status, reason)
	}
	if status, reason := messagingStatusFromHealth(&metapkg.WABAHealthStatus{CanSendMessage: "AVAILABLE"}); status != channel.MessagingAvailable || reason != "" {
		t.Fatalf("available: got %q %q", status, reason)
	}
}
