package overviewdigest

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// TodoRowLister is the store surface the root wiring uses to batch-read the lifecycle columns (PR #22879) that
// live on db.TodoRow rather than the in-memory root Todo view. The production *db.DB and the test store fakes
// that implement ListTodos satisfy it; a storeless service does not and the digest degrades.
type TodoRowLister interface {
	ListTodos(context.Context) ([]db.TodoRow, error)
}

// LifecycleRows batch-reads the lifecycle columns keyed by todo id. A read error yields an empty map so the
// digest still renders its other hard signals.
func LifecycleRows(ctx context.Context, lister TodoRowLister) map[string]db.TodoRow {
	if lister == nil {
		return map[string]db.TodoRow{}
	}
	rows, err := lister.ListTodos(ctx)
	if err != nil {
		return map[string]db.TodoRow{}
	}
	out := make(map[string]db.TodoRow, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

// KindForID derives the coarse PriorityItem.Kind from the persisted id convention and whether the row carries a
// hydrated ask card. The todo_ask_ prefix is owned by the lifecycle package's same convention; the subpackage
// keeps the mapping so the root wiring stays a thin field copy.
func KindForID(id string, hasAsk bool) assistantwire.OverviewDigestKind {
	switch {
	case strings.HasPrefix(id, "todo_ask_"):
		return assistantwire.OverviewDigestKindAsk
	case strings.HasPrefix(id, "todo_od_"):
		return assistantwire.OverviewDigestKindDecision
	case hasAsk:
		return assistantwire.OverviewDigestKindAsk
	default:
		return assistantwire.OverviewDigestKindTodo
	}
}
