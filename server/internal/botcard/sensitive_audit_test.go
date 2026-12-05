package botcard

import (
	"errors"
	"testing"
)

// TestSensitiveContentRejected reproduces the observed Feishu 230028 content-audit /
// EMAIL_ADDRESS rejection class (jarvisd 2026-12-03 digest/board storm) in both the structured
// APIError form and the canonical text form the error carries across the app bus.
func TestSensitiveContentRejected(t *testing.T) {
	productionMsg := "The messages do NOT pass the audit, ext=contain sensitive data: EMAIL_ADDRESS"
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"structured api error", &APIError{Op: "send", Code: 230028, Msg: productionMsg}, true},
		{"update api error", &APIError{Op: "update card", Code: 230028, Msg: productionMsg}, true},
		{"canonical send text", errors.New("feishu send: 230028 " + productionMsg), true},
		{"canonical update text", errors.New("feishu update card: 230028 " + productionMsg), true},
		{"email marker only", errors.New("feishu send: 230001 invalid: EMAIL_ADDRESS field"), true},
		{"nil", nil, false},
		{"plain error", errors.New("network timeout"), false},
		{"rate limited 230020", &APIError{Op: "send", Code: 230020, Msg: "too many messages"}, false},
		{"not in chat 230002", &APIError{Op: "send", Code: 230002, Msg: "bot not in chat"}, false},
		{"card refused 230099", &APIError{Op: "send", Code: 230099, Msg: "invalid card"}, false},
		{"card refused text", errors.New("feishu send: 230099 card content invalid"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SensitiveContentRejected(tc.err); got != tc.want {
				t.Fatalf("SensitiveContentRejected(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
