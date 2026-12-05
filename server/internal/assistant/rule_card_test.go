package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// ruleCard is a card the manager's own rules ask with about sid's turn on box (wakes run out, a usage limit refused
// again, a closeout's unblock: user), as actOn opens it. The triage model never opens a card (#22121), so a test about
// what a card does (its answer, its deferral, its restart) starts from one of these.
func ruleCard(t *testing.T, s *Service, sid, line string, qs ...proto.Question) proto.Interaction {
	t.Helper()
	return ruleWorkCard(t, s, sid, proto.WorkState{Line: line, Questions: qs})
}

// ruleWorkCard is ruleCard for a wait w names (its Line, Questions, Wait, Then…): blocked on the user, by the rules.
func ruleWorkCard(t *testing.T, s *Service, sid string, w proto.WorkState) proto.Interaction {
	t.Helper()
	ctx := context.Background()
	v := s.newWorkView(ctx)
	c, ok := v.session("box", sid)
	if !ok {
		t.Fatalf("no session %s", sid)
	}
	w.Phase, w.On, w.By, w.TurnAt, w.At = proto.WorkBlocked, proto.WaitUser, workByRule, c.UpdatedAt, time.Now().UTC()
	e := db.SessionWork{MachineID: "box", SessionID: sid, TurnAt: c.UpdatedAt, Work: w}
	e.InteractionID = s.openCard("box", c, w)
	e.Work.InteractionID = wireids.InteractionID(e.InteractionID)
	s.putWork(ctx, e)
	s.workEvent("box", sid, "triaged", map[string]any{"phase": string(w.Phase), "on": w.On, "by": workByRule, "line": w.Line})
	s.work.mu.Lock()
	ix, ok := s.work.cards[e.InteractionID]
	s.work.mu.Unlock()
	if !ok {
		t.Fatalf("rule card for %s did not open", sid)
	}
	return ix
}

// choice is a question with one option per label.
func choice(q string, labels ...string) proto.Question {
	out := proto.Question{Question: q}
	for _, l := range labels {
		out.Options = append(out.Options, proto.QuestionOption{Label: l})
	}
	return out
}
