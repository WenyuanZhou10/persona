package cardburst

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestTrackerStormCoalescesThenTripsFailClosed(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, func() time.Time { return now })

	const scope = "task:todo_storm_1"
	justTrippedCount := 0
	for i := 1; i <= 125; i++ {
		now = now.Add(time.Second)
		ix := bashPermission(fmt.Sprintf("ix-%d", i), "sess-1", fmt.Sprintf("curl -sL https://example.com/item/%d -o /tmp/item-%d.dat", i, i))
		v := tr.Observe(scope, ix)
		switch {
		case i <= 2:
			if !v.AllowNormal() || v.SuppressNotification() || v.Tripped() {
				t.Fatalf("card %d: expected normal verdict, got coalesced=%v tripped=%v", i, v.Coalesced(), v.Tripped())
			}
			if _, ok := v.FailClosedResolution(ix); ok {
				t.Fatalf("card %d: normal card must not produce fail-closed resolution", i)
			}
		case i <= 5:
			if !v.Coalesced() || !v.SuppressNotification() || v.Tripped() {
				t.Fatalf("card %d: expected coalesced verdict, got coalesced=%v tripped=%v", i, v.Coalesced(), v.Tripped())
			}
			if !strings.Contains(v.CoalesceNote(), fmt.Sprintf("%dx", i)) {
				t.Fatalf("card %d: coalesce note %q missing count", i, v.CoalesceNote())
			}
			if sv, ok := tr.ShouldSuppressNotification(ix.ID); !ok || sv.Count() != i {
				t.Fatalf("card %d: expected ShouldSuppressNotification true with count %d, got ok=%v count=%d", i, i, ok, sv.Count())
			}
		default:
			if !v.Tripped() || !v.SuppressNotification() {
				t.Fatalf("card %d: expected tripped verdict", i)
			}
			if v.JustTripped() {
				justTrippedCount++
			}
			res, ok := v.FailClosedResolution(ix)
			if !ok {
				t.Fatalf("card %d: expected fail-closed resolution for permission", i)
			}
			if res.Allow == nil || *res.Allow {
				t.Fatalf("card %d: SECURITY VIOLATION: breaker must fail closed with Allow=false, got %+v", i, res.Allow)
			}
			if !strings.Contains(res.Message, "fail-closed") || !strings.Contains(res.Message, fmt.Sprintf("item-%d.dat", i)) {
				t.Fatalf("card %d: denial message missing fail-closed explanation or latest sample: %q", i, res.Message)
			}
		}
	}
	if justTrippedCount != 1 {
		t.Fatalf("expected JustTripped exactly once across 125-card storm, got %d", justTrippedCount)
	}
}

func TestTrackerNeverAutoAllowsAnyKind(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 2, 3, func() time.Time { return now })

	kinds := []proto.Interaction{
		bashPermission("p", "s1", "curl https://example.com/1"),
		{ID: "pl", SessionID: "s1", Kind: proto.IxPlan, Plan: "Step 1: download files"},
		{ID: "q", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion", Questions: []proto.Question{{Question: "Continue batch 1?"}}},
		{ID: "sc", SessionID: "s1", Kind: proto.IxScreen, Screen: "Continue? [y/n]"},
		{ID: "el", SessionID: "s1", Kind: proto.IxElicitation, MCPServerName: "srv", Elicitation: &proto.Elicitation{Mode: "form", Message: "Confirm step 1"}},
	}
	for _, base := range kinds {
		for i := 1; i <= 5; i++ {
			ix := base
			ix.ID = fmt.Sprintf("%s-%d", base.ID, i)
			v := tr.Observe("session:s1", ix)
			res, ok := v.FailClosedResolution(ix)
			if res.Allow != nil && *res.Allow {
				t.Fatalf("kind %s card %d: never allowed to auto-allow", ix.Kind, i)
			}
			if res.Approve != nil && *res.Approve {
				t.Fatalf("kind %s card %d: never allowed to auto-approve plan", ix.Kind, i)
			}
			if i >= 3 {
				if !v.Tripped() {
					t.Fatalf("kind %s card %d: expected breaker tripped", ix.Kind, i)
				}
				switch ix.Kind {
				case proto.IxPermission:
					if !ok || res.Allow == nil || *res.Allow {
						t.Fatalf("permission must fail closed with Allow=false")
					}
				case proto.IxPlan:
					if !ok || res.Approve == nil || *res.Approve || res.Feedback == "" {
						t.Fatalf("plan must fail closed with Approve=false and Feedback")
					}
				default:
					if ok {
						t.Fatalf("kind %s must not synthesize bogus allow/deny resolution; only suppress noise", ix.Kind)
					}
					if !v.SuppressNotification() {
						t.Fatalf("kind %s must still suppress notifications while tripped", ix.Kind)
					}
				}
			}
		}
	}
}

func TestTrackerDoesNotInterfereWithDistinctPatternsOrScopes(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 2, 3, func() time.Time { return now })

	// Trip breaker for Bash curl GET on task A.
	for i := 1; i <= 4; i++ {
		tr.Observe("task:A", bashPermission(fmt.Sprintf("a-%d", i), "s1", fmt.Sprintf("curl https://example.com/%d", i)))
	}
	if !tr.Observe("task:A", bashPermission("a-check", "s1", "curl https://example.com/99")).Tripped() {
		t.Fatal("expected task:A curl GET to be tripped")
	}

	// 1. Different tool on same task A -> unaffected.
	if v := tr.Observe("task:A", proto.Interaction{ID: "w1", SessionID: "s1", Kind: proto.IxPermission, ToolName: "Write"}); !v.AllowNormal() {
		t.Fatalf("different tool on same task must be unaffected, got coalesced=%v tripped=%v", v.Coalesced(), v.Tripped())
	}
	// 2. Higher-risk command on same task A -> unaffected.
	if v := tr.Observe("task:A", bashPermission("del1", "s1", "curl -X DELETE https://example.com/99")); !v.AllowNormal() {
		t.Fatalf("distinct HTTP method on same task must be unaffected, got coalesced=%v tripped=%v", v.Coalesced(), v.Tripped())
	}
	// 3. Question interaction on same task A -> unaffected.
	if v := tr.Observe("task:A", proto.Interaction{
		ID: "q1", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
		Questions: []proto.Question{{Question: "Pick deployment target?"}},
	}); !v.AllowNormal() {
		t.Fatalf("question card on same task must be unaffected")
	}
	// 4. Same curl GET on different task B -> unaffected.
	if v := tr.Observe("task:B", bashPermission("b1", "s2", "curl https://example.com/1")); !v.AllowNormal() {
		t.Fatalf("same command on different task must be unaffected")
	}
}

func TestTrackerResetOnApprovalAndWindowExpiryButNotOnDenial(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 5, func() time.Time { return now })

	const scope = "task:retry"
	deny := false
	allow := true

	// Sequential denied retry storm: denials must NOT reset the counter, so the breaker still trips!
	var firstIx proto.Interaction
	for i := 1; i <= 5; i++ {
		now = now.Add(5 * time.Second)
		ix := bashPermission(fmt.Sprintf("r-%d", i), "s1", fmt.Sprintf("curl https://restricted.example.com/%d", i))
		if i == 1 {
			firstIx = ix
		}
		v := tr.Observe(scope, ix)
		if i < 5 {
			if tr.OnResolved(scope, ix, proto.Resolution{Allow: &deny}, "resolved") {
				t.Fatalf("card %d: denial must not reset burst state", i)
			}
		} else if !v.Tripped() {
			t.Fatalf("card 5 after repeated denials must trip fail-closed breaker")
		}
	}

	// Positive resolution (user/supervisor approves) resets the open breaker immediately.
	if !tr.OnResolved(scope, firstIx, proto.Resolution{Allow: &allow}, "resolved") {
		t.Fatal("expected positive approval resolution to reset tripped breaker")
	}
	if v := tr.Observe(scope, bashPermission("after-approve", "s1", "curl https://restricted.example.com/100")); !v.AllowNormal() {
		t.Fatalf("expected normal verdict right after positive approval reset, got coalesced=%v tripped=%v", v.Coalesced(), v.Tripped())
	}

	// Trip again and verify automatic clean reset after cooldown expires.
	for i := 2; i <= 5; i++ {
		now = now.Add(2 * time.Second)
		tr.Observe(scope, bashPermission(fmt.Sprintf("again-%d", i), "s1", fmt.Sprintf("curl https://restricted.example.com/%d", 100+i)))
	}
	if !tr.Observe(scope, bashPermission("still-open", "s1", "curl https://restricted.example.com/200")).Tripped() {
		t.Fatal("expected breaker open before cooldown elapses")
	}
	now = now.Add(3*time.Minute + time.Second)
	if v := tr.Observe(scope, bashPermission("after-cooldown", "s1", "curl https://restricted.example.com/201")); !v.AllowNormal() || v.Count() != 1 {
		t.Fatalf("expected clean reset after cooldown, got normal=%v count=%d", v.AllowNormal(), v.Count())
	}
}

func TestTrackerIdempotentObservePerInteractionID(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 5, func() time.Time { return now })

	ix := bashPermission("resumable-1", "s1", "curl https://example.com/1")
	for i := 0; i < 10; i++ {
		v := tr.Observe("session:s1", ix)
		if !v.AllowNormal() || v.Count() != 1 {
			t.Fatalf("repeat %d of same interaction ID must not inflate count: normal=%v count=%d", i, v.AllowNormal(), v.Count())
		}
	}
}

func TestTrackerConcurrentSafety(t *testing.T) {
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, time.Now)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			scope := fmt.Sprintf("task:%d", worker%3)
			allow := true
			deny := false
			for i := 0; i < 40; i++ {
				ix := bashPermission(fmt.Sprintf("w%d-i%d", worker, i), fmt.Sprintf("s%d", worker%3),
					fmt.Sprintf("curl -s https://example.com/res/%d", i))
				v := tr.Observe(scope, ix)
				if v.Tripped() {
					res, ok := v.FailClosedResolution(ix)
					if !ok || res.Allow == nil || *res.Allow {
						t.Errorf("concurrent tripped verdict failed open: ok=%v res=%+v", ok, res)
						return
					}
				}
				_, _ = tr.ShouldSuppressNotification(ix.ID)
				if i%15 == 0 {
					tr.OnResolved(scope, ix, proto.Resolution{Allow: &allow}, "resolved")
				} else if i%5 == 0 {
					tr.OnResolved(scope, ix, proto.Resolution{Allow: &deny}, "resolved")
				} else {
					tr.OnFinished(ix.ID)
				}
			}
			if worker%4 == 0 {
				tr.ResetScope(scope)
			}
		}(g)
	}
	wg.Wait()
}
