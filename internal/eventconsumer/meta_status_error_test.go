package eventconsumer

import "testing"

func TestMetaStatusError(t *testing.T) {
	raw := []byte(`{"statuses":[
		{"id":"wamid.other","status":"failed","errors":[{"code":1,"title":"x"}]},
		{"id":"wamid.A","status":"failed","errors":[{"code":131042,"title":"Business eligibility payment issue",
			"message":"Business eligibility payment issue","error_data":{"details":"Message failed to send because there were one or more errors related to your payment method."}}]}
	]}`)

	code, title, detail := metaStatusError(raw, "wamid.A")
	if code != 131042 || title != "Business eligibility payment issue" || detail == "" || detail == title {
		t.Fatalf("got %d %q %q", code, title, detail)
	}
	if code, _, _ := metaStatusError(raw, "wamid.missing"); code != 0 {
		t.Fatalf("unknown wamid should yield no error, got %d", code)
	}
	if code, _, _ := metaStatusError([]byte(`not json`), "wamid.A"); code != 0 {
		t.Fatalf("bad json should yield no error, got %d", code)
	}
}

func TestMetaFailureReason(t *testing.T) {
	cases := []struct {
		code          int
		title, detail string
		want          string
	}{
		{131031, "Business Account locked", "", "Meta locked this WhatsApp Business account. Check Account quality in WhatsApp Manager and request a review. (Meta 131031)"},
		{999, "Some title", "Some detail", "Some detail (Meta 999)"},
		{999, "Some title", "", "Some title (Meta 999)"},
		{0, "", "", "Meta did not deliver this message."},
	}
	for _, c := range cases {
		if got := metaFailureReason(c.code, c.title, c.detail); got != c.want {
			t.Errorf("metaFailureReason(%d) = %q, want %q", c.code, got, c.want)
		}
	}
}
