package assistant

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/overviewdigest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/wireids"
)

// overviewDigestRoutes registers the server-owned overview digest (PR-D2). All scoring, clustering and the HTTP
// handler live in internal/assistant/overviewdigest; this root file only wires the already-projected todo rows,
// the category catalog/assignments, direction labels and schedule backoff state into the component's DTOs. The
// route pattern is assistantwire.RouteOverviewDigest, so the hub relays it like /api/v1/assistant/tasks and
// TestRoutesAreTheWireOnes stays exact.
func (s *Service) overviewDigestRoutes() {
	s.handle(assistantwire.RouteOverviewDigest, overviewdigest.Handler(s))
}

// OverviewDigestInput implements overviewdigest.Source: it assembles the deterministic input from the same
// hydrated read the To-dos board uses (views, ask cards, decision rounds), the category projection and the
// schedule book. It performs no scoring itself.
func (s *Service) OverviewDigestInput(ctx context.Context) (assistantwire.OverviewDigestInput, error) {
	snapshot, err := s.readTodoList(ctx, false)
	if err != nil {
		return assistantwire.OverviewDigestInput{}, err
	}
	rows := snapshot.rows
	s.decorateTodoCategories(ctx, rows)

	categoryNames := map[string]string{}
	if cats, err := s.readTodoCategorySettings(ctx); err == nil {
		for _, c := range cats.Categories {
			categoryNames[string(c.ID)] = c.Name
		}
	}
	directionNames := s.todoDirectionLabels(ctx, snapshot.settings)
	// The lifecycle clocks/state (PR #22879) live on db.TodoRow, not on the in-memory root Todo view; the
	// component's LifecycleRows batches them through the store's ListTodos surface. A store without it (a bare
	// test service) simply omits the lifecycle signals.
	life := map[string]db.TodoRow{}
	if lister, ok := s.store().(overviewdigest.TodoRowLister); ok {
		life = overviewdigest.LifecycleRows(ctx, lister)
	}

	in := assistantwire.OverviewDigestInput{
		Now:            s.todoViewNow().UTC(),
		CategoryNames:  categoryNames,
		DirectionNames: directionNames,
		Items:          make([]assistantwire.OverviewDigestItem, 0, len(rows)),
	}
	for i := range rows {
		t := &rows[i]
		section, _ := classifyBoardSection(*t)
		item := assistantwire.OverviewDigestItem{
			ID:             assistantwire.OverviewDigestID(t.ID),
			Title:          t.Title,
			Open:           t.DoneAt == nil,
			BoardBucket:    string(section),
			CategoryID:     t.TodoCategoryAssignment.CategoryID,
			DirectionID:    wireids.ConversationID(t.EffectiveDirectionID),
			Project:        strings.TrimSpace(t.Project),
			CreatedAt:      t.CreatedAt,
			Priority:       t.Priority,
			DueAt:          digestTimeValue(t.DueAt),
			RemindAt:       digestTimeValue(t.RemindAt),
			PartOf:         strings.TrimSpace(t.PartOf),
			After:          slices.Clone(t.After),
			ConversationID: wireids.ConversationID(t.ConversationID),
			Origin:         t.Origin,
		}
		if lr, ok := life[t.ID]; ok {
			item.LifecycleState = assistantwire.OverviewLifecycleState(lr.LifecycleState)
			item.ExpiresAt = digestTimeValue(lr.ExpiresAt)
			item.ReviewAt = digestTimeValue(lr.ReviewAt)
		}
		item.Kind = overviewdigest.KindForID(t.ID, t.Ask != nil)
		if t.Ask != nil {
			if !t.Ask.AskedAt.IsZero() {
				item.WaitingSince = t.Ask.AskedAt
			}
			item.AskWaiting = true
			// The push level the existing escalation rule assigns to this decision's why_owner is the readily
			// available P0/P1 signal; the digest's p0_card/p1_card reasons stay deterministic from it.
			if why := strings.TrimSpace(t.Ask.WhyOwner); why != "" {
				item.PushLevel = strings.ToLower(escalateLevel(why, false))
				item.Irreversible = why == whyIrreversible
				item.Outward = why == whyVisible
			}
		} else if strings.HasPrefix(t.ID, "todo_od_") && s.outsideBackingPending(t.ID) {
			// An outside decision's backing to-do may not carry the hydrated ask in this read; the accept book
			// is the durable pending truth.
			item.AskWaiting = true
			item.Kind = overviewdigest.KindDecision
		}
		in.Items = append(in.Items, item)
	}

	for _, task := range s.tasksView(ctx, nil) {
		in.Tasks = append(in.Tasks, assistantwire.OverviewDigestTask{
			ID:                  assistantwire.OverviewDigestID(task.ID),
			Title:               task.Title,
			Enabled:             task.Enabled,
			DeterministicFails:  task.DeterministicFails,
			FailureBackoffUntil: task.FailureBackoffUntil,
			NextRun:             task.NextRun,
		})
	}
	return in, nil
}

// digestTimeValue dereferences a persisted optional clock into the value-time DTO field (zero when unset).
func digestTimeValue(p *time.Time) time.Time {
	if p == nil {
		return time.Time{}
	}
	return *p
}
