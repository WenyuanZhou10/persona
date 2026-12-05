package node

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/host"
)

func codexQueueEntryWithText(id, text string) codexQueueEntry {
	var e codexQueueEntry
	e.ID = id
	e.Input = []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{{Type: "text", Text: text}}
	return e
}

func TestPlanCodexQueuedNow(t *testing.T) {
	entries := []codexQueueEntry{
		codexQueueEntryWithText("q1", "first queued note"),
		codexQueueEntryWithText("q2", "second queued note"),
	}
	got, err := planCodexQueuedNow("first queued note", entries)
	if err != nil {
		t.Fatalf("unique match: %v", err)
	}
	if got.ID != "q1" {
		t.Fatalf("wanted q1, got %q", got.ID)
	}

	// The screen prefix and surrounding whitespace Persona's parse leaves are normalized.
	got, err = planCodexQueuedNow("  ↳ second queued note\n", entries)
	if err != nil || got.ID != "q2" {
		t.Fatalf("normalized match: id=%q err=%v", got.ID, err)
	}

	// A one-line truncated projection matches the longer stored text by prefix.
	long := strings.Repeat("abcdefghij ", 10)
	truncated := long[:40]
	got, err = planCodexQueuedNow(truncated, []codexQueueEntry{codexQueueEntryWithText("qlong", long)})
	if err != nil || got.ID != "qlong" {
		t.Fatalf("prefix match: id=%q err=%v", got.ID, err)
	}

	if _, err := planCodexQueuedNow("first queued note", nil); err == nil || rpcCode(err) != "send_now_unsupported" {
		t.Fatalf("empty persistent queue must be unsupported, got %v", err)
	}
	if _, err := planCodexQueuedNow("", entries); err == nil || rpcCode(err) != "nothing_queued" {
		t.Fatalf("empty wanted text must be nothing_queued, got %v", err)
	}
	if _, err := planCodexQueuedNow("not in the queue", entries); err == nil || rpcCode(err) != "send_now_unrecognized" {
		t.Fatalf("no match must be unrecognized, got %v", err)
	}

	dup := []codexQueueEntry{
		codexQueueEntryWithText("a", "same text"),
		codexQueueEntryWithText("b", "same text"),
	}
	if _, err := planCodexQueuedNow("same text", dup); err == nil || rpcCode(err) != "send_now_unrecognized" {
		t.Fatalf("ambiguous match must be unrecognized, got %v", err)
	}

	// Entries without an id are never selected (delete could not target them).
	noID := []codexQueueEntry{codexQueueEntryWithText("", "same text")}
	if _, err := planCodexQueuedNow("same text", noID); err == nil {
		t.Fatal("entry without id must not match")
	}
}

func TestCodexSendNowWithoutAppServerOwnerIsUnsupported(t *testing.T) {
	// A pane Codex with no registered codex registry/owner must be refused honestly by the
	// sendQueuedNow codex branch rather than falling into the Claude key path.
	n := &Node{
		hosts:  host.NewRegistry(&bareHost{kind: host.Orca}),
		agents: map[string]host.Agent{"cx1": {Agent: "codex", PaneID: "orca:t9:l1"}},
	}
	err := n.sendQueuedNow(context.Background(), "cx1")
	if err == nil || rpcCode(err) != "send_now_unsupported" {
		t.Fatalf("expected send_now_unsupported, got %v", err)
	}
	// It must be the Codex reconcile refusal (no app-server route), not the legacy
	// "only Claude Code and Antigravity" pane-key refusal: proves the codex dispatch exists.
	if !strings.Contains(err.Error(), "app-server route") {
		t.Fatalf("expected the Codex app-server refusal, got %v", err)
	}

	// Unknown agents stay on the original hard refusal.
	n2 := &Node{agents: map[string]host.Agent{"x1": {Agent: "some-other-cli"}}}
	if err := n2.sendQueuedNow(context.Background(), "x1"); err == nil || rpcCode(err) != "send_now_unsupported" {
		t.Fatalf("unknown agent must stay unsupported, got %v", err)
	}
}

func TestCodexQueueTextMatches(t *testing.T) {
	cases := []struct {
		name string
		p, s string
		want bool
	}{
		{"equal", "hello", "hello", true},
		{"screen prefix", "↳ hello", "hello", true},
		{"whitespace", "  hello\n", "hello", true},
		{"different", "hello", "world", false},
		{"empty", "", "hello", false},
		{"short unrelated prefix rejected", "abc", "abcdefghijklmnop", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := codexQueueTextMatches(tc.p, tc.s); got != tc.want {
				t.Fatalf("match(%q,%q)=%v want %v", tc.p, tc.s, got, tc.want)
			}
		})
	}
}
