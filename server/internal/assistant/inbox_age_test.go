//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
)

func TestInboxNoiseAgeOutPersistsAndCanBeUndone(t *testing.T) {
	h := newInboxHub(t)
	ctx := t.Context()
	now := time.Now()
	old := now.Add(-8 * 24 * time.Hour)
	ids := []string{"mail:noise-1", "mail:noise-2"}
	for _, id := range ids {
		it := InboxItem{ID: id, Source: "mail", Kind: KindMail, Tier: TierNoise, UpdatedAt: old}
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.st.PutInboxItem(ctx, id, raw, old, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	readList := func() []InboxItem {
		t.Helper()
		raw, _ := getInbox(t, h, "")
		var out struct{ Items []InboxItem }
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out.Items
	}
	before := readList()
	if len(before) != len(ids) {
		t.Fatalf("open rows missing from the list: %+v", before)
	}
	for _, it := range before {
		if it.Status != StatusNoise || it.Now != NowFolded {
			t.Fatalf("before sweep: %s has status %q and now %q", it.ID, it.Status, it.Now)
		}
	}
	h.ageOutInboxNoise(ctx, now)
	if changes := h.in.changes(); len(changes) != 1 || len(changes[0].Items) != len(ids) {
		t.Fatalf("sweep should publish one change for both rows: %+v", changes)
	}
	list := readList()
	if len(list) != len(ids) {
		t.Fatalf("done rows missing from the list: %+v", list)
	}
	for _, it := range list {
		if it.DoneAt == nil || !it.DoneAt.Equal(now) || it.DoneBy != "aged_out" ||
			it.Now != "done_aged_out" || it.Status != "" || !it.UpdatedAt.Equal(old) ||
			!slices.ContainsFunc(it.Chain, func(e InboxChainEntry) bool {
				return e.Kind == ChainDone && e.By == "aged_out" && e.At.Equal(now)
			}) {
			t.Fatalf("listed row after sweep: %+v", it)
		}
	}

	restarted := newInboxHub(t)
	restarted.setStore(func() Store { return h.st })
	if err := restarted.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := historyIDs(t, restarted.routes(), ""); !slices.Equal(got, []string{ids[1], ids[0]}) {
		t.Fatalf("done history after restart: %v", got)
	}
	if got := restarted.inboxList(false); len(got) != len(ids) || got[0].DoneBy != doneByAgedOut || got[1].DoneBy != doneByAgedOut {
		t.Fatalf("list after restart: %+v", got)
	}
	it, err := restarted.setInboxDone(ctx, ids[0], false, false)
	if err != nil || !it.open() || it.DoneBy != "" || it.Now != NowFolded {
		t.Fatalf("undo age-out: %+v, %v", it, err)
	}
}

func TestInboxNoiseAgeOutKeepsIneligibleItems(t *testing.T) {
	h := newInboxHub(t)
	ctx := t.Context()
	now := time.Now()
	st := &noiseAgeOutLinkStore{inboxMemStore: h.st}
	h.setStore(func() Store { return st })
	if err := h.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		id   string
		edit func(*InboxItem)
	}{
		{"recent", func(it *InboxItem) { it.UpdatedAt = now.Add(-6 * 24 * time.Hour) }},
		{"boundary", func(it *InboxItem) { it.UpdatedAt = now.Add(-inboxWindow) }},
		{"action", func(it *InboxItem) { it.Tier = TierAction }},
		{"fyi", func(it *InboxItem) { it.Tier = TierFYI }},
		{"untriaged", func(it *InboxItem) { it.Tier = "" }},
		{"user-folder", func(it *InboxItem) { it.Folder, it.FolderBy = "Projects", FolderByUser }},
		{"merged-member", func(it *InboxItem) { it.MergedInto = "another-item" }},
		{"handoff", func(it *InboxItem) { it.Handoffs = []InboxHandoff{{SessionID: "session"}} }},
		{"follow-up", func(it *InboxItem) { it.Follow = &InboxFollow{CheckAt: &now} }},
		{"handling", func(it *InboxItem) { it.Handling = &InboxHandling{State: HandlingWaiting} }},
		{"deferred", func(it *InboxItem) { it.Agent = &InboxAgent{DeferredAt: &now} }},
		{"task-agent", func(it *InboxItem) { it.Agent = &InboxAgent{TodoID: "task"} }},
		{"task-forward", func(it *InboxItem) { it.TodoForward = &InboxTodoForward{TodoID: "task"} }},
		{"task-parent", func(it *InboxItem) { it.Parent = &InboxParent{Kind: ParentTodo, ID: "task"} }},
		{"todo-backlink", nil},
		{"task-link", nil},
	}
	old := now.Add(-30 * 24 * time.Hour)
	for _, tc := range tests {
		it := &InboxItem{ID: tc.id, Source: "mail", Kind: KindMail, Tier: TierNoise, StartedAt: old, UpdatedAt: old}
		if tc.edit != nil {
			tc.edit(it)
		}
		h.putItems(it)
	}
	modelFiled := &InboxItem{ID: "model-folder", Source: "mail", Kind: KindMail, Tier: TierNoise, UpdatedAt: old,
		Folder: "Projects", FolderBy: FolderByModel}
	h.putItems(modelFiled)

	h.ageOutInboxNoise(ctx, now)
	h.inbox.mu.Lock()
	defer h.inbox.mu.Unlock()
	for _, tc := range tests {
		if it := h.inbox.items[tc.id]; it.DoneAt != nil || it.DoneBy != "" {
			t.Errorf("%s was filed: %v, %q", tc.id, it.DoneAt, it.DoneBy)
		}
	}
	if modelFiled.DoneBy != doneByAgedOut {
		t.Fatalf("model folder prevented age-out: %+v", modelFiled)
	}
}

type noiseAgeOutLinkStore struct{ *inboxMemStore }

func (*noiseAgeOutLinkStore) InboxTodoLinks(_ context.Context, _ []string) ([]db.InboxTodoLink, error) {
	return []db.InboxTodoLink{
		{InboxItem: "todo-backlink", Todo: "task", Backlink: true},
		{InboxItem: "task-link", Todo: "task"},
	}, nil
}

func TestInboxNoiseAgeOutAllowsNewThreadActivity(t *testing.T) {
	h := newInboxHub(t)
	ctx := t.Context()
	now := time.Now()
	previous := thing("old", now.Add(-8*24*time.Hour))
	previous.Tier = connector.TierNoise
	id := connectorInboxItemID("example", previous.Thread, previous.Last)
	if err := h.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	old := &InboxItem{ID: id, Source: "example", UpdatedAt: previous.At}
	fillConnectorItem(old, previous)
	h.putItems(old)

	if err := h.InboxCollected(ctx, assistantwire.InboxRound{}); err != nil {
		t.Fatal(err)
	}
	if items := h.inboxList(true); len(items) != 1 || items[0].DoneBy != doneByAgedOut {
		t.Fatalf("ordinary collection did not age out noise: %+v", items)
	}
	latest := thing("new", now)
	latest.Tier = connector.TierNoise
	src := assistantwire.InboxSource{ID: "example", Name: "Example", Things: []connector.InboxThing{previous, latest}}
	if err := h.InboxCollected(ctx, assistantwire.InboxRound{Sources: []assistantwire.InboxSource{src}}); err != nil {
		t.Fatal(err)
	}
	items := h.inboxList(true)
	newID := connectorInboxItemID(src.ID, latest.Thread, latest.Last)
	if len(items) != 2 || items[0].ID != newID || !items[0].open() || items[0].Now != NowFolded ||
		items[1].ID != id || items[1].DoneBy != doneByAgedOut {
		t.Fatalf("new activity should file a fresh open row: %+v", items)
	}
}
