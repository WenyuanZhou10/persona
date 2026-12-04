package lifecycle

import (
	"context"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// AgedAskStore is the optional database projection used by the existing aged-decision briefing.
type AgedAskStore interface {
	ListAgedLifecycleAskTodos(ctx context.Context) ([]db.TodoRow, error)
}

// AgedBriefLines returns the briefing rows for open question-to-dos marked needs_recheck or expired, formatted with the
// same one-line/100-rune clipping as the root aged-decision rows. It is a read projection for the existing digest, not
// a push and not a close operation: an unavailable store or a read error adds no rows, matching the other optional
// decision-ledger reads in that path.
func AgedBriefLines(ctx context.Context, store any) []string {
	st, ok := store.(AgedAskStore)
	if !ok || st == nil {
		return nil
	}
	rows, err := st.ListAgedLifecycleAskTodos(ctx)
	if err != nil {
		return nil
	}
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, "• "+textfmt.Clip(textfmt.OneLine(row.Title), 100))
	}
	return lines
}
