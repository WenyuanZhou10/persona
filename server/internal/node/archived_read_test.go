package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestCodexRemoteThreadArchivedClearsUnreadAndHidesSession(t *testing.T) {
	n := remoteTestNode(t)
	home := n.codexHome()
	_, c := connectRemoteFixture(t, n, home, "one", remoteRaw)

	// Thread initially listed as StatusDone (unread) on the app-server.
	rows := n.codexSessions(map[string]bool{})
	if len(rows) != 1 || rows[0].SourceThreadID != remoteRaw || rows[0].Status != proto.StatusDone {
		t.Fatalf("before thread/archived: %+v", rows)
	}

	// Downstream app-server archives the thread: status settles to idle and thread leaves active codexSessions.
	params, _ := json.Marshal(map[string]any{"threadId": remoteRaw})
	c.message(codexMessage{Method: "thread/archived", Params: params})
	c.mu.Lock()
	th := c.threads[remoteRaw]
	c.mu.Unlock()
	if !th.archived || th.status != proto.StatusIdle {
		t.Fatalf("after thread/archived: archived=%v status=%q, want true / %q", th.archived, th.status, proto.StatusIdle)
	}
	if rows := n.codexSessions(map[string]bool{}); len(rows) != 0 {
		t.Fatalf("archived app-server thread stayed listed: %+v", rows)
	}

	// Unarchiving clears the archived marker and restores listing.
	c.message(codexMessage{Method: "thread/unarchived", Params: params})
	if rows := n.codexSessions(map[string]bool{}); len(rows) != 1 || rows[0].SourceThreadID != remoteRaw {
		t.Fatalf("after thread/unarchived: %+v", rows)
	}
}

func TestCodexSQLiteArchivedHidesSessionAndMarksLivePaneIdle(t *testing.T) {
	noFakeCodexBus(t)
	n, _, _ := herdrNode(t)
	n.codices = newCodexRegistry()
	n.codices.scan = func() []codexProcess { return nil }
	n.codices.checked = func() ([]codexProcess, bool) { return nil, true }
	fixtureCodexIndex(n.codices)
	home := n.codexHome()
	project := t.TempDir()
	now := time.Now().Truncate(time.Millisecond)

	// Write both an active control thread (appOld) and an archived thread (appArchived) whose rollout is still under sessions/.
	writeAppRollout(t, home, appOld, project, now)
	writeAppRollout(t, home, appArchived, project, now)
	writeCodexApp(t, home, project, codexAppSchema+
		codexAppRow(appOld, rolloutPath(home, appOld), project, "Active in DB", now, 0)+
		codexAppRow(appArchived, rolloutPath(home, appArchived), project, "Archived in DB", now, 1))
	n.configureCodex(proto.CodexConfig{Homes: []string{home}, LegacyHome: home})

	// Prime the App DB cache (as normal inventory refreshes do) and verify codexSessions lists appOld while hiding appArchived.
	codexAppThreads(home)
	rows := n.codexSessions(map[string]bool{})
	if len(rows) != 1 || rows[0].SourceThreadID != appOld {
		t.Fatalf("SQLite archived=1 filter got %+v, want only %s", rows, appOld)
	}

	// Even when a live terminal pane still holds that thread with StatusDone, sessionList downgrades it to StatusIdle.
	n.mu.Lock()
	n.agents = map[string]host.Agent{
		appArchived: {
			PaneID:      "p-codex",
			Agent:       "codex",
			AgentStatus: proto.StatusDone,
			Cwd:         project,
		},
	}
	n.mu.Unlock()
	list := n.sessionList(context.Background(), false)
	var found *proto.Session
	for i := range list {
		if list[i].SessionID == appArchived {
			found = &list[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("live pane for %s missing from sessionList", appArchived)
	}
	if found.Status != proto.StatusIdle {
		t.Fatalf("live pane for SQLite-archived Codex session has status %q, want %q", found.Status, proto.StatusIdle)
	}
}

func TestCodexLivePaneArchivedInArchivedSessionsBecomesIdle(t *testing.T) {
	n, _, _ := herdrNode(t)
	home := n.codexHome()
	cwd := t.TempDir()
	writeRollout(t, n.home, remoteRaw, cwd, time.Now(), time.Now())
	active := rolloutPath(home, remoteRaw)
	archived := filepath.Join(home, "archived_sessions", filepath.Base(active))
	if err := os.MkdirAll(filepath.Dir(archived), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(active, archived); err != nil {
		t.Fatal(err)
	}
	expireRollouts(home, true)

	n.mu.Lock()
	n.agents = map[string]host.Agent{
		remoteRaw: {
			PaneID:      "p-codex-arch",
			Agent:       "codex",
			AgentStatus: proto.StatusDone,
			Cwd:         cwd,
		},
	}
	n.mu.Unlock()
	list := n.sessionList(context.Background(), false)
	var found *proto.Session
	for i := range list {
		if list[i].SessionID == remoteRaw {
			found = &list[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("live pane for %s missing from sessionList", remoteRaw)
	}
	if found.Status != proto.StatusIdle {
		t.Fatalf("live pane for archived_sessions Codex thread has status %q, want %q", found.Status, proto.StatusIdle)
	}
}

func TestClaudeDesktopArchivedLiveProcessAndPaneStayIdle(t *testing.T) {
	n, _, home := herdrNode(t)
	noPaneEnv(t)
	_, third := useDesktopDirs(t)
	at := false
	attended(t, &at)
	now := time.Now().UnixMilli()

	// Transcript with claude-desktop entrypoint and an end-of-turn blocked ask.
	writeTranscript(t, home, home, sidA, time.Now(),
		`{"type":"user","uuid":"u1","timestamp":"2026-12-05T00:00:00Z","cwd":"`+home+`","sessionId":"`+sidA+`","entrypoint":"claude-desktop","message":{"role":"user","content":"ship it?"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-12-05T00:00:04Z","cwd":"`+home+`","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"`+endOfTurnTool+`","input":{"recap":"r","ask":"Deploy now?","blocked":true}}]}}`,
		`{"type":"user","uuid":"r1","parentUuid":"a1","timestamp":"2026-12-05T00:00:05Z","cwd":"`+home+`","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"shown"}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"r1","timestamp":"2026-12-05T00:00:06Z","cwd":"`+home+`","message":{"role":"assistant","content":[{"type":"text","text":"Ready."}]}}`,
		strings.Repeat(" ", 4096))
	// Mark archived=true in Claude Desktop index with an unseen turn edge.
	writeDesktopEntry(t, third, "a", sidA, true, nil, desktopTimes(now-60_000, now-5_000))
	forgetOfflineScan()

	// 1. Live background claude-desktop process must remain StatusIdle (never StatusDone and never escalated to StatusBlocked).
	proc := claudeProc{
		SessionID:  sidA,
		Cwd:        home,
		Status:     "idle",
		Entrypoint: "claude-desktop",
		StartedAt:  now - 60_000,
	}
	outside := n.claudeSessions([]claudeProc{proc}, map[string]bool{}, map[string]bool{})
	if len(outside) != 1 || outside[0].Status != proto.StatusIdle {
		t.Fatalf("archived Claude Desktop live proc got %+v, want single StatusIdle row", outside)
	}

	// 2. A live terminal pane carrying that desktop-surface session with StatusDone also settles to StatusIdle.
	n.mu.Lock()
	n.agents = map[string]host.Agent{
		sidA: {
			PaneID:      "p-claude-desk",
			Agent:       "claude",
			AgentStatus: proto.StatusDone,
			Cwd:         home,
		},
	}
	n.mu.Unlock()
	list := n.sessionList(context.Background(), false)
	var found *proto.Session
	for i := range list {
		if list[i].SessionID == sidA {
			found = &list[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("live pane for %s missing from sessionList", sidA)
	}
	if found.Status != proto.StatusIdle {
		t.Fatalf("live pane for archived Claude Desktop session has status %q, want %q", found.Status, proto.StatusIdle)
	}
}

func TestNormalizeRuntimeRowsArchivedDoneBecomesIdle(t *testing.T) {
	h := &runtimeConn{
		hello: runtimeHello{Runtime: "custom-rt", Agent: "custom-rt", Name: "Custom"},
	}
	rows := normalizeRuntimeRows(h, []proto.Session{
		{SessionID: "rt-1", Title: "Archived done", Status: proto.StatusDone, Archived: true},
		{SessionID: "rt-2", Title: "Active done", Status: proto.StatusDone, Archived: false},
	}, func(_, text string) string { return text })
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(rows))
	}
	if rows[0].Status != proto.StatusIdle {
		t.Fatalf("archived runtime row status = %q, want %q", rows[0].Status, proto.StatusIdle)
	}
	if rows[1].Status != proto.StatusDone {
		t.Fatalf("active runtime row status = %q, want %q", rows[1].Status, proto.StatusDone)
	}
}
