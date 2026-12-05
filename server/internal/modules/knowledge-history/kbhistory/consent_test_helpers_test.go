package kbhistory

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// Test-only bridges over the consent helpers, so the driver tests read like the old plan methods while the rules
// stay in internal/kb/historyconsent.

func mustRegenerate(t *testing.T, p *Plan, chats []connectorwire.HistoryChat, now time.Time) {
	t.Helper()
	if err := regeneratePlan(p, chats, now); err != nil {
		t.Fatal(err)
	}
}

func mustRevoke(t *testing.T, p *Plan) {
	t.Helper()
	if err := revokePlan(p); err != nil {
		t.Fatal(err)
	}
}

func mustApprove(t *testing.T, p *Plan, sel *kb.Selection, ret kb.Retention, now time.Time) {
	t.Helper()
	if err := approvePlan(p, sel, ret, now); err != nil {
		t.Fatal(err)
	}
}
