package assistant

import (
	"context"
	"testing"
	"time"
)

func TestTemporaryFailuresRespectConfiguredBudget(t *testing.T) {
	s, f := modelRetryService(t)
	ctx := context.Background()
	const errText = "API Error: 529 {\"type\":\"overloaded_error\"}"
	const budget = 6
	f.setHello(func(h *Hello) { h.Agents.Triage.MaxRetries = budget })

	f.setSessions("box", apiErrorTurn("s1", errText))
	triage(t, s, "s1")

	for continuation := 1; continuation <= budget; continuation++ {
		e := entryOf(t, s, "s1")
		if e.WakeAt == nil {
			t.Fatalf("continuation %d was not scheduled after %d failed continuations: entry %+v; sent %v",
				continuation, continuation-1, e, f.sentToAgents())
		}

		s.workTick(ctx, e.WakeAt.Add(time.Nanosecond))
		got := f.sentToAgents()
		if len(got) != continuation {
			t.Fatalf("after continuation %d: sent %d continuations %v, want %d", continuation, len(got), got, continuation)
		}
		want := "s1: " + autoContinueTextForTest(continueText)
		if got[continuation-1] != want {
			t.Fatalf("continuation %d sent %q, want %q", continuation, got[continuation-1], want)
		}

		failAgain(t, s, f, continuation, errText)
	}

	if e := entryOf(t, s, "s1"); e.WakeAt != nil || !e.Work.WakeAt.IsZero() || e.Work.Attempts != budget || e.Work.Max != budget {
		t.Fatalf("the configured retry budget did not stop the session: %+v", e)
	}
}
