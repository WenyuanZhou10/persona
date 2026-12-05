package overviewdigest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/overviewdigest"
	"github.com/nwverse/persona/server/internal/db"
)

func TestKindForID(t *testing.T) {
	tests := []struct {
		id     string
		hasAsk bool
		want   string
	}{
		{"todo_ask_ix_1", false, overviewdigest.KindAsk},
		{"todo_ask_ix_1", true, overviewdigest.KindAsk},
		{"todo_od_abcd1234", false, overviewdigest.KindDecision},
		{"todo_od_abcd1234", true, overviewdigest.KindDecision},
		{"todo_manual_1", true, overviewdigest.KindAsk},
		{"todo_manual_1", false, overviewdigest.KindTodo},
		{"", false, overviewdigest.KindTodo},
	}
	for _, tc := range tests {
		if got := string(overviewdigest.KindForID(tc.id, tc.hasAsk)); got != tc.want {
			t.Errorf("KindForID(%q, %v) = %q, want %q", tc.id, tc.hasAsk, got, tc.want)
		}
	}
}

type fakeLister struct {
	rows []db.TodoRow
	err  error
}

func (f fakeLister) ListTodos(context.Context) ([]db.TodoRow, error) {
	return f.rows, f.err
}

func TestLifecycleRows(t *testing.T) {
	rows := []db.TodoRow{
		{ID: "a", LifecycleState: db.ItemLifecycleExpired},
		{ID: "b", LifecycleState: db.ItemLifecycleActive},
	}
	got := overviewdigest.LifecycleRows(context.Background(), fakeLister{rows: rows})
	if len(got) != 2 || got["a"].LifecycleState != db.ItemLifecycleExpired || got["b"].ID != "b" {
		t.Fatalf("rows = %+v", got)
	}
	if got := overviewdigest.LifecycleRows(context.Background(), fakeLister{err: errors.New("db down")}); len(got) != 0 {
		t.Fatalf("error lister should yield empty map, got %+v", got)
	}
	if got := overviewdigest.LifecycleRows(context.Background(), nil); len(got) != 0 {
		t.Fatalf("nil lister should yield empty map, got %+v", got)
	}
}
