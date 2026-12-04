package keptwatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/keptwatch"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

const testRelaySettingKey = "assistant.relay"

// instrumentedLaterStore implements assistant.Store, settingRevisionCAS, and keptwatch.LaterStore
// in memory while recording exact write counts, byte volumes, and touched conversation IDs.
type instrumentedLaterStore struct {
	mu       sync.Mutex
	settings map[string][]byte
	revs     map[string]int64

	nextID   int64
	items    map[int64]db.RelayLaterRow
	byLegacy map[string]int64
	sends    map[string]db.RelayLaterSendRow

	failSettingKey map[string]error
	failLoadLater  error
	failAppend     error
	failPutSend    error
	failSettle     error

	relaySettingWrites int
	relaySettingBytes  int
	appendCalls        int
	appendLastBytes    int
	appendTouched      []string
	putSendCalls       int
	putSendLastBytes   int
	settleCalls        int
	settleTouched      []string
	importCalls        int
}

func newInstrumentedLaterStore() *instrumentedLaterStore {
	return &instrumentedLaterStore{
		settings:       map[string][]byte{},
		revs:           map[string]int64{},
		items:          map[int64]db.RelayLaterRow{},
		byLegacy:       map[string]int64{},
		sends:          map[string]db.RelayLaterSendRow{},
		failSettingKey: map[string]error{},
	}
}

func (s *instrumentedLaterStore) Setting(_ context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failSettingKey[key]; err != nil {
		return false, err
	}
	raw, ok := s.settings[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (s *instrumentedLaterStore) PutSetting(_ context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[key] = raw
	s.revs[key]++
	if key == testRelaySettingKey {
		s.relaySettingWrites++
		s.relaySettingBytes += len(raw)
	}
	return nil
}

func (s *instrumentedLaterStore) SettingWithRevision(_ context.Context, key string, out any) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failSettingKey[key]; err != nil {
		return 0, false, err
	}
	raw, ok := s.settings[key]
	if !ok {
		return 0, false, nil
	}
	return s.revs[key], true, json.Unmarshal(raw, out)
}

func (s *instrumentedLaterStore) CompareSettingRevision(_ context.Context, key string, expectedRev int64, v any) (int64, bool, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return 0, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revs[key] != expectedRev {
		return 0, false, nil
	}
	s.revs[key]++
	s.settings[key] = raw
	if key == testRelaySettingKey {
		s.relaySettingWrites++
		s.relaySettingBytes += len(raw)
	}
	return s.revs[key], true, nil
}

// Unused platform.Store stubs (plans/feed/placements are not exercised by relay-later tests).
func (*instrumentedLaterStore) PutPlacement(context.Context, db.PlacementRow) error     { return nil }
func (*instrumentedLaterStore) PutModelRouting(context.Context, db.ModelRoutingRow) error { return nil }
func (*instrumentedLaterStore) CreateTaskPlan(context.Context, db.TaskPlanRow) error  { return nil }
func (*instrumentedLaterStore) TaskPlan(context.Context, string) (*db.TaskPlanRow, error) {
	return nil, db.ErrTaskPlanNotFound
}
func (*instrumentedLaterStore) TaskPlansByID(context.Context, []string) ([]db.TaskPlanRow, error) {
	return nil, nil
}
func (*instrumentedLaterStore) TaskPlans(context.Context, string) ([]db.TaskPlanRow, error) {
	return nil, nil
}
func (*instrumentedLaterStore) UpdateTaskPlan(context.Context, string, string, string, json.RawMessage, time.Time) (bool, error) {
	return false, nil
}
func (*instrumentedLaterStore) AppendFeed(context.Context, db.FeedRow) error { return nil }
func (*instrumentedLaterStore) Feed(context.Context, string, time.Time, int) ([]db.FeedRow, error) {
	return nil, nil
}
func (*instrumentedLaterStore) FeedItem(context.Context, string) (*db.FeedRow, error) { return nil, nil }
func (*instrumentedLaterStore) MarkFeedSent(context.Context, string, string, time.Time, json.RawMessage) ([]db.FeedRow, error) {
	return nil, nil
}
func (*instrumentedLaterStore) FeedByRef(context.Context, string, []string, int) ([]db.FeedRow, error) {
	return nil, nil
}

// keptwatch.LaterStore implementation:
func (s *instrumentedLaterStore) LoadRelayLater(context.Context) ([]db.RelayLaterRow, []db.RelayLaterSendRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failLoadLater != nil {
		return nil, nil, s.failLoadLater
	}
	items := make([]db.RelayLaterRow, 0, len(s.items))
	for _, r := range s.items {
		r.Payload = slices.Clone(r.Payload)
		items = append(items, r)
	}
	slices.SortFunc(items, func(a, b db.RelayLaterRow) int {
		if a.ConversationID != b.ConversationID {
			return strings.Compare(a.ConversationID, b.ConversationID)
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	sends := make([]db.RelayLaterSendRow, 0, len(s.sends))
	for _, r := range s.sends {
		r.Payload = slices.Clone(r.Payload)
		sends = append(sends, r)
	}
	slices.SortFunc(sends, func(a, b db.RelayLaterSendRow) int {
		return strings.Compare(a.CarryKey, b.CarryKey)
	})
	return items, sends, nil
}

func (s *instrumentedLaterStore) AppendRelayLater(_ context.Context, row db.RelayLaterRow, evictIDs []int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failAppend != nil {
		return 0, s.failAppend
	}
	for _, id := range evictIDs {
		if cur, ok := s.items[id]; ok && cur.ConversationID == row.ConversationID {
			delete(s.items, id)
			if cur.LegacyKey != "" {
				delete(s.byLegacy, cur.LegacyKey)
			}
		}
	}
	s.nextID++
	row.ID = s.nextID
	row.Payload = slices.Clone(row.Payload)
	s.items[row.ID] = row
	s.appendCalls++
	s.appendLastBytes = len(row.Payload)
	s.appendTouched = append(s.appendTouched, row.ConversationID)
	return row.ID, nil
}

func (s *instrumentedLaterStore) PutRelayLaterSend(_ context.Context, row db.RelayLaterSendRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failPutSend != nil {
		return s.failPutSend
	}
	row.Payload = slices.Clone(row.Payload)
	s.sends[row.CarryKey] = row
	s.putSendCalls++
	s.putSendLastBytes = len(row.Payload)
	return nil
}

func (s *instrumentedLaterStore) SettleRelayLater(_ context.Context, conversationID string, deleteItemIDs []int64, dropCarryKey string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failSettle != nil {
		return s.failSettle
	}
	for _, id := range deleteItemIDs {
		if cur, ok := s.items[id]; ok && cur.ConversationID == conversationID {
			delete(s.items, id)
			if cur.LegacyKey != "" {
				delete(s.byLegacy, cur.LegacyKey)
			}
		}
	}
	if dropCarryKey != "" {
		delete(s.sends, dropCarryKey)
	}
	s.settleCalls++
	s.settleTouched = append(s.settleTouched, conversationID)
	return nil
}

func (s *instrumentedLaterStore) UpdateRelayLaterItems(_ context.Context, updates []db.RelayLaterRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range updates {
		if cur, ok := s.items[u.ID]; ok && cur.ConversationID == u.ConversationID {
			cur.DeferredWake = u.DeferredWake
			cur.LookBy = u.LookBy
			cur.LookByTold = u.LookByTold
			cur.Payload = slices.Clone(u.Payload)
			s.items[u.ID] = cur
		}
	}
	return nil
}

func (s *instrumentedLaterStore) DeleteRelayLaterItems(_ context.Context, deleteItemIDs []int64, dropCarryKeys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range deleteItemIDs {
		if cur, ok := s.items[id]; ok {
			delete(s.items, id)
			if cur.LegacyKey != "" {
				delete(s.byLegacy, cur.LegacyKey)
			}
		}
	}
	for _, key := range dropCarryKeys {
		delete(s.sends, key)
	}
	return nil
}

func (s *instrumentedLaterStore) ImportLegacyRelayLater(_ context.Context, items []db.RelayLaterRow, sends []db.RelayLaterSendRow) ([]db.RelayLaterRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.RelayLaterRow, 0, len(items))
	for _, r := range items {
		if r.LegacyKey != "" {
			if id, ok := s.byLegacy[r.LegacyKey]; ok {
				r.ID = id
				out = append(out, r)
				continue
			}
		}
		s.nextID++
		r.ID = s.nextID
		r.Payload = slices.Clone(r.Payload)
		s.items[r.ID] = r
		if r.LegacyKey != "" {
			s.byLegacy[r.LegacyKey] = r.ID
		}
		out = append(out, r)
	}
	for _, sr := range sends {
		if _, exists := s.sends[sr.CarryKey]; exists {
			continue
		}
		sr.Payload = slices.Clone(sr.Payload)
		s.sends[sr.CarryKey] = sr
	}
	s.importCalls++
	return out, nil
}

func (s *instrumentedLaterStore) seedRawSetting(key string, raw []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[key] = slices.Clone(raw)
	s.revs[key]++
}

func (s *instrumentedLaterStore) relaySettingRaw() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.settings[testRelaySettingKey])
}

func (s *instrumentedLaterStore) itemsForConv(conv string) []db.RelayLaterRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []db.RelayLaterRow
	for _, r := range s.items {
		if r.ConversationID == conv {
			out = append(out, r)
		}
	}
	return out
}

type quietTestHub struct {
	mu       sync.Mutex
	sessions []proto.Session
	snaps    []assistant.Snapshot
	sent     map[string][]string
}

func (h *quietTestHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{
		Locale:    "en",
		Assistant: assistant.Placement{MachineID: "server"},
	}, nil
}

func (h *quietTestHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	switch call.Method {
	case assistant.DeviceSessionsList:
		h.mu.Lock()
		list := slices.Clone(h.sessions)
		h.mu.Unlock()
		return json.Marshal(map[string]any{"sessions": list})
	case assistant.DeviceSessionGet:
		var in struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &in)
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, sess := range h.sessions {
			if sess.SessionID == in.SessionID {
				return json.Marshal(map[string]any{"session": sess, "ok": true})
			}
		}
		return json.Marshal(map[string]any{"ok": false})
	case assistant.DeviceSessionSend, assistantwire.DeviceAssistantSend:
		var in struct {
			SessionID string `json:"session_id"`
			Text      string `json:"text"`
		}
		_ = json.Unmarshal(call.Params, &in)
		h.mu.Lock()
		if h.sent == nil {
			h.sent = map[string][]string{}
		}
		h.sent[in.SessionID] = append(h.sent[in.SessionID], in.Text)
		h.mu.Unlock()
		return json.Marshal(map[string]any{"ok": true})
	}
	return json.RawMessage(`{}`), nil
}

func (h *quietTestHub) lastSent(sid string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := h.sent[sid]
	if len(list) == 0 {
		return ""
	}
	return list[len(list)-1]
}

func (*quietTestHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*quietTestHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (*quietTestHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*quietTestHub) Broadcast(context.Context, assistant.Broadcast) {}
func (h *quietTestHub) Snapshot(_ context.Context, snap assistant.Snapshot) (assistant.SnapshotResult, error) {
	h.mu.Lock()
	h.snaps = append(h.snaps, snap)
	h.mu.Unlock()
	return assistant.SnapshotResult{}, nil
}
func (*quietTestHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (*quietTestHub) Tell(string, any) error                                   { return nil }

func newTestService(st *instrumentedLaterStore, sessions ...proto.Session) (*assistant.Service, *quietTestHub) {
	hub := &quietTestHub{sessions: sessions}
	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
	})
	return svc, hub
}

func postQuietAs(svc *assistant.Service, id, deviceID, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/"+id+"/quiet-messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	if deviceID != "" {
		req.Header.Set(assistantwire.DeviceIDHeader, deviceID)
	}
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	return rec
}

func postQuiet(svc *assistant.Service, id, body string) *httptest.ResponseRecorder {
	return postQuietAs(svc, id, "", body)
}

func TestServiceRelayLaterMigrationAndWriteAmplificationElimination(t *testing.T) {
	ctx := context.Background()
	st := newInstrumentedLaterStore()
	now := time.Now().UTC()

	// Seed a realistic ~1.5 MB legacy settings['assistant.relay'] JSON row containing:
	// - 1 active unrelated queue entry (must remain intact in settings['assistant.relay'])
	// - 10 conversations in legacy `later`
	// - 400 manager once_id carry reservations in legacy `later_sends` (~3.8 KB each)
	legacyLater := map[string][]map[string]any{}
	for i := range 10 {
		conv := fmt.Sprintf("conv-%d", i)
		legacyLater[conv] = []map[string]any{
			{
				"from":       "lead-0",
				"from_title": "Release Lead",
				"tool":       "conversation_send",
				"text":       fmt.Sprintf("Migrated quiet note for %s", conv),
				"at":         now.Add(-time.Hour),
				"queued_at":  now.Add(-time.Hour),
			},
		}
	}
	legacySends := map[string]map[string]any{}
	bigContext := strings.Repeat("quiet relay history entry; ", 140) // ~3.8 KB
	for i := range 400 {
		key := keptwatch.CarryKey(fmt.Sprintf("conv-%d", i%10), fmt.Sprintf("mgr-once-%04d", i))
		legacySends[key] = map[string]any{
			"at":   now.Add(-2 * time.Hour),
			"text": bigContext,
		}
	}
	legacyBlob, err := json.Marshal(map[string]any{
		"queue": map[string][]map[string]any{
			"conv-0": {{"from": "lead-0", "tool": "conversation_send", "text": "active queue item", "at": now}},
		},
		"later":       legacyLater,
		"later_sends": legacySends,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(legacyBlob) < 1_500_000 {
		t.Fatalf("expected ~1.5MB legacy blob, got %d bytes", len(legacyBlob))
	}
	st.seedRawSetting(testRelaySettingKey, legacyBlob)

	sessions := []proto.Session{
		{SessionID: "lead-0", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: "Release Lead"},
		{SessionID: "conv-target", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: "Target"},
	}
	for i := range 10 {
		sessions = append(sessions, proto.Session{
			SessionID: fmt.Sprintf("conv-%d", i),
			MachineID: "server",
			Assistant: true,
			Status:    proto.StatusIdle,
			Title:     fmt.Sprintf("Worker %d", i),
		})
	}
	svc, hub := newTestService(st, sessions...)

	// Enqueue one ~300B quiet message into conv-target via the external quiet-messages API (#22494).
	// This triggers the one-time online migration on load and then appends only the single target row.
	rec := postQuiet(svc, "conv-target", `{"text":"Small quiet bookkeeping update.","from_title":"CI","idempotency_key":"k-1"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("post quiet-messages: status=%d body=%s", rec.Code, rec.Body.String())
	}

	shrunkRaw := st.relaySettingRaw()
	t.Logf("settings['assistant.relay'] size: legacy=%d B -> post-migration=%d B (%.1fx smaller)",
		len(legacyBlob), len(shrunkRaw), float64(len(legacyBlob))/float64(len(shrunkRaw)))
	if len(shrunkRaw) > 1024 {
		t.Fatalf("settings['assistant.relay'] did not shrink after migration: %d B", len(shrunkRaw))
	}
	var afterSettings map[string]any
	if err := json.Unmarshal(shrunkRaw, &afterSettings); err != nil {
		t.Fatal(err)
	}
	if _, hasLater := afterSettings["later"]; hasLater {
		t.Fatal("legacy `later` field still present in settings['assistant.relay']")
	}
	if _, hasLaterSends := afterSettings["later_sends"]; hasLaterSends {
		t.Fatal("legacy `later_sends` field still present in settings['assistant.relay']")
	}
	if _, hasQueue := afterSettings["queue"]; !hasQueue {
		t.Fatal("unrelated `queue` state lost from settings['assistant.relay'] during migration")
	}

	// Verify all 10 migrated conversations + 400 legacy carry reservations + 1 new item are in dedicated tables.
	st.mu.Lock()
	totalItems, totalSends := len(st.items), len(st.sends)
	writesAfterMigration := st.relaySettingWrites
	st.mu.Unlock()
	if totalItems != 11 || totalSends != 400 {
		t.Fatalf("migrated state counts: items=%d (want 11), sends=%d (want 400)", totalItems, totalSends)
	}

	// Now enqueue another quiet message via conversation_send(wake: false) on conv-target:
	// MUST perform ZERO writes to settings['assistant.relay'] and write < 1 KB scoped only to conv-target!
	res := svc.Tool(ctx, assistant.ToolCall{
		MachineID: "server",
		SessionID: "lead-0",
		Name:      "conversation_send",
		Arguments: json.RawMessage(`{"id":"conv-target","text":"Second small quiet note.","wake":false}`),
	})
	if res.IsError {
		t.Fatalf("conversation_send(wake:false) failed: %+v", res)
	}
	st.mu.Lock()
	settingsDelta := st.relaySettingWrites - writesAfterMigration
	lastAppendBytes := st.appendLastBytes
	lastAppendConv := st.appendTouched[len(st.appendTouched)-1]
	st.mu.Unlock()
	if settingsDelta != 0 {
		t.Fatalf("conversation_send(wake:false) wrote settings['assistant.relay'] %d times, want 0", settingsDelta)
	}
	if lastAppendBytes >= 1024 || lastAppendConv != "conv-target" {
		t.Fatalf("append write amplification or scope leak: bytes=%d conv=%q", lastAppendBytes, lastAppendConv)
	}
	t.Logf("single quiet enqueue: settings writes=0, table row write=%d B (vs %d B legacy blob)", lastAppendBytes, len(legacyBlob))

	// A waking conversation_send carries both quiet messages for conv-target in FIFO order, saves only one small
	// carry reservation row in assistant_relay_later_sends, and deletes only conv-target's consumed rows on delivery.
	// Note: conversation_send(wake:true) records hop/fanout metadata in settings['assistant.relay'], which stays < 1 KB
	// (never growing back with later or later_sends).
	wakeRes := svc.Tool(ctx, assistant.ToolCall{
		MachineID: "server",
		SessionID: "lead-0",
		Name:      "conversation_send",
		Arguments: json.RawMessage(`{"id":"conv-target","text":"Check the latest updates.","wake":true}`),
	})
	if wakeRes.IsError {
		t.Fatalf("waking conversation_send failed: %+v", wakeRes)
	}
	carried := hub.lastSent("conv-target")
	if !strings.Contains(carried, "Small quiet bookkeeping update.") ||
		!strings.Contains(carried, "Second small quiet note.") ||
		!strings.HasSuffix(carried, "\nCheck the latest updates.") {
		t.Fatalf("waking send did not carry both quiet messages:\n%s", carried)
	}
	// Verify FIFO ordering: first posted message appears before second posted message.
	if strings.Index(carried, "Small quiet bookkeeping update.") > strings.Index(carried, "Second small quiet note.") {
		t.Fatalf("quiet messages delivered out of FIFO order:\n%s", carried)
	}

	st.mu.Lock()
	putSendCalls := st.putSendCalls
	putSendBytes := st.putSendLastBytes
	settleConv := st.settleTouched[len(st.settleTouched)-1]
	importsBeforeRestart := st.importCalls
	st.mu.Unlock()
	if putSendCalls != 1 || putSendBytes >= 4096 || settleConv != "conv-target" {
		t.Fatalf("carry/settle unexpected stats: putSendCalls=%d putSendBytes=%d settleConv=%q", putSendCalls, putSendBytes, settleConv)
	}
	// Verify settings['assistant.relay'] stayed tiny (< 1 KB) with zero later/later_sends fields even after wake delivery.
	afterWakeRaw := st.relaySettingRaw()
	if len(afterWakeRaw) > 1024 || strings.Contains(string(afterWakeRaw), `"later"`) || strings.Contains(string(afterWakeRaw), `"later_sends"`) {
		t.Fatalf("settings['assistant.relay'] regrew or re-added legacy fields (%d B): %s", len(afterWakeRaw), string(afterWakeRaw))
	}
	if left := st.itemsForConv("conv-target"); len(left) != 0 {
		t.Fatalf("conv-target items not cleared after delivery: %+v", left)
	}
	// Unrelated migrated conversations must remain completely untouched.
	for i := range 10 {
		if rows := st.itemsForConv(fmt.Sprintf("conv-%d", i)); len(rows) != 1 {
			t.Fatalf("unrelated conv-%d disturbed: len=%d", i, len(rows))
		}
	}

	// Restart a brand-new Service on the same store: zero re-migration, and migrated conv-1 (whose Queue is empty;
	// conv-0 intentionally retains its seeded Queue item) drains cleanly!
	restarted, hub2 := newTestService(st, sessions...)
	wake1 := restarted.Tool(ctx, assistant.ToolCall{
		MachineID: "server",
		SessionID: "lead-0",
		Name:      "conversation_send",
		Arguments: json.RawMessage(`{"id":"conv-1","text":"Status?","wake":true}`),
	})
	if wake1.IsError {
		t.Fatalf("restarted waking send(conv-1): %+v", wake1)
	}
	if text1 := hub2.lastSent("conv-1"); !strings.Contains(text1, "Migrated quiet note for conv-1") {
		t.Fatalf("migrated quiet note missing after restart: %q", text1)
	}
	if left := st.itemsForConv("conv-1"); len(left) != 0 {
		t.Fatalf("migrated conv-1 not cleared after restart delivery: %+v", left)
	}
	st.mu.Lock()
	importsAfterRestart := st.importCalls
	st.mu.Unlock()
	if importsAfterRestart != importsBeforeRestart {
		t.Fatalf("restart triggered unnecessary re-migration: imports=%d->%d", importsBeforeRestart, importsAfterRestart)
	}
}

func TestServiceRelayLaterExternalSubQuotaDedupAndFailureResilience(t *testing.T) {
	ctx := context.Background()
	st := newInstrumentedLaterStore()
	sessions := []proto.Session{
		{SessionID: "lead-0", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: "Lead"},
		{SessionID: "conv-1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: "Conv1"},
	}
	svc, _ := newTestService(st, sessions...)

	// 1. Idempotency deduplication while queued and after consumption.
	r1 := postQuiet(svc, "conv-1", `{"text":"Note A","idempotency_key":"dedup-1"}`)
	if r1.Code != http.StatusAccepted {
		t.Fatalf("first post: %d %s", r1.Code, r1.Body.String())
	}
	r2 := postQuiet(svc, "conv-1", `{"text":"Note A","idempotency_key":"dedup-1"}`)
	if r2.Code != http.StatusOK || !strings.Contains(r2.Body.String(), `"deduplicated":true`) {
		t.Fatalf("duplicate queued post: %d %s", r2.Code, r2.Body.String())
	}
	if len(st.itemsForConv("conv-1")) != 1 {
		t.Fatalf("duplicate queued post inserted extra row: %d", len(st.itemsForConv("conv-1")))
	}

	// Consume Note A via a waking conversation_send, then verify post-consumption dedup still returns 200 deduplicated.
	if wakeRes := svc.Tool(ctx, assistant.ToolCall{
		MachineID: "server", SessionID: "lead-0", Name: "conversation_send",
		Arguments: json.RawMessage(`{"id":"conv-1","text":"Read","wake":true}`),
	}); wakeRes.IsError {
		t.Fatalf("consume Note A: %+v", wakeRes)
	}
	if len(st.itemsForConv("conv-1")) != 0 {
		t.Fatalf("Note A not consumed: %d", len(st.itemsForConv("conv-1")))
	}
	r3 := postQuiet(svc, "conv-1", `{"text":"Note A","idempotency_key":"dedup-1"}`)
	if r3.Code != http.StatusOK || !strings.Contains(r3.Body.String(), `"deduplicated":true`) {
		t.Fatalf("post-consumption dedup failed: %d %s", r3.Code, r3.Body.String())
	}

	// 2. External sub-quota: 10 internal + 12 external -> 10 internal preserved, only 10 external kept.
	for i := range 10 {
		res := svc.Tool(ctx, assistant.ToolCall{
			MachineID: "server", SessionID: "lead-0", Name: "conversation_send",
			Arguments: json.RawMessage(fmt.Sprintf(`{"id":"conv-1","text":"internal-%d","wake":false}`, i)),
		})
		if res.IsError {
			t.Fatalf("internal %d: %+v", i, res)
		}
	}
	for i := range 12 {
		r := postQuiet(svc, "conv-1", fmt.Sprintf(`{"text":"ext-%d","idempotency_key":"ext-%d"}`, i, i))
		if r.Code != http.StatusAccepted {
			t.Fatalf("external %d: %d %s", i, r.Code, r.Body.String())
		}
	}
	rows := st.itemsForConv("conv-1")
	if len(rows) != 20 {
		t.Fatalf("total rows = %d, want 20", len(rows))
	}
	intCount, extCount := 0, 0
	for _, row := range rows {
		if row.Tool == "external_quiet_note" {
			extCount++
		} else {
			intCount++
		}
	}
	if intCount != 10 || extCount != 10 {
		t.Fatalf("sub-quota violated: internal=%d external=%d, want 10/10", intCount, extCount)
	}

	// 3. Storage failure on AppendRelayLater fails closed (503) without corrupting stored rows.
	st.mu.Lock()
	st.failAppend = errors.New("db write error")
	st.mu.Unlock()
	rFail := postQuiet(svc, "conv-1", `{"text":"should fail","idempotency_key":"fail-1"}`)
	if rFail.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on AppendRelayLater error, got %d %s", rFail.Code, rFail.Body.String())
	}
	st.mu.Lock()
	st.failAppend = nil
	st.mu.Unlock()

	// 4. Read outage on LoadRelayLater degrades owner send gracefully without losing queued rows.
	st.mu.Lock()
	st.failLoadLater = errors.New("transient table read error")
	st.mu.Unlock()
	svcOutage, _ := newTestService(st, sessions...)
	outageParams, err := svcOutage.SendParams(ctx, assistant.SendParams{
		MachineID: "server", SessionID: "conv-1", Human: true,
		Params: map[string]any{"text": "Owner msg during outage", "client_msg_id": "outage-1"},
	})
	if err != nil || outageParams["text"] != "Owner msg during outage" {
		t.Fatalf("owner send did not degrade cleanly during LoadRelayLater outage: params=%+v err=%v", outageParams, err)
	}
	st.mu.Lock()
	st.failLoadLater = nil
	st.mu.Unlock()
	if len(st.itemsForConv("conv-1")) != 20 {
		t.Fatalf("queued items lost during read outage: %d", len(st.itemsForConv("conv-1")))
	}
}

func TestServiceRelayLaterConcurrentEnqueueAndDrainRace(t *testing.T) {
	ctx := context.Background()
	st := newInstrumentedLaterStore()
	const convs = 8
	sessions := []proto.Session{
		{SessionID: "lead-0", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Title: "Lead"},
	}
	for i := range convs {
		sessions = append(sessions, proto.Session{
			SessionID: fmt.Sprintf("conv-%d", i),
			MachineID: "server",
			Assistant: true,
			Status:    proto.StatusIdle,
			Title:     fmt.Sprintf("Conv %d", i),
		})
	}
	svc, _ := newTestService(st, sessions...)

	// Concurrently enqueue quiet messages across 8 conversations via both POST /quiet-messages and conversation_send(wake:false):
	// must trigger zero settings['assistant.relay'] writes and zero data races.
	var wg sync.WaitGroup
	for i := range convs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			conv := fmt.Sprintf("conv-%d", idx)
			for j := range 5 {
				rec := postQuietAs(svc, conv, fmt.Sprintf("dev-%d", idx), fmt.Sprintf(`{"text":"ext-%d-%d","idempotency_key":"c-%d-%d"}`, idx, j, idx, j))
				if rec.Code != http.StatusAccepted {
					t.Errorf("conv %s post %d: %d %s", conv, j, rec.Code, rec.Body.String())
					return
				}
				res := svc.Tool(ctx, assistant.ToolCall{
					MachineID: "server",
					SessionID: "lead-0",
					Name:      "conversation_send",
					Arguments: json.RawMessage(fmt.Sprintf(`{"id":%q,"text":"int-%d-%d","wake":false}`, conv, idx, j)),
				})
				if res.IsError {
					t.Errorf("conv %s quiet send %d: %+v", conv, j, res)
					return
				}
			}
		}(i)
	}
	wg.Wait()

	st.mu.Lock()
	totalItems, relayWritesAfterEnqueue := len(st.items), st.relaySettingWrites
	st.mu.Unlock()
	if totalItems != convs*10 {
		t.Fatalf("expected %d quiet items across %d conversations, got %d", convs*10, convs, totalItems)
	}
	if relayWritesAfterEnqueue != 0 {
		t.Fatalf("concurrent quiet enqueues wrote settings['assistant.relay'] %d times, want 0", relayWritesAfterEnqueue)
	}
	for i := range convs {
		conv := fmt.Sprintf("conv-%d", i)
		if rows := st.itemsForConv(conv); len(rows) != 10 {
			t.Fatalf("%s expected 10 rows, got %d", conv, len(rows))
		}
	}
}
