package node

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// #21579: when an owner send hits a condition that normally replaces the process (here the CLAUDE.md digest went
// stale after start), a process that is mid-compaction must be kept: the message is written to it and Claude Code
// queues it behind the compaction. Killing the compacting process instead leaves session.compaction=running forever
// (the replacement carries no compaction flags). The process must not be restarted, which the fake CLI records by
// appending one argv line per spawn.
func TestAssistantSendKeepsCompactingProcessForRestart(t *testing.T) {
	f := cliTest(t)
	cwd := t.TempDir()
	id, err := f.n.assistantSend(context.Background(), "", cwd, "claude", "first hello", nil, "", "", cliExec())
	if err != nil {
		t.Fatal(err)
	}
	f.idle(t, id)

	// Let the first turn's result settle, then make later user lines not answer immediately so the simulated
	// compaction stays in flight for the assertions.
	if err := os.WriteFile(filepath.Join(f.dir, "hold"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	p := f.proc(id)
	if p == nil {
		t.Fatal("no process for the conversation")
	}
	startedPID := p.cmd.Process.Pid

	// Simulate an in-place main-chat compaction on the live process and its session record.
	startedAt := time.Now().UTC().Add(-time.Second)
	p.mu.Lock()
	p.compacting, p.manual = true, true
	p.lastActive = time.Now()
	p.mu.Unlock()
	f.n.setCompaction(id, "", &proto.Compaction{State: proto.CompactionRunning, StartedAt: startedAt})

	// The instructions file the process started without now exists with content: instructionsStale() would force a
	// fresh process on the next send in the ordinary idle path.
	if err := os.WriteFile(filepath.Join(cwd, "CLAUDE.md"), []byte("# Persona instructions\nnew prompts after upgrade\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := f.n.assistantSend(context.Background(), id, "", "", "owner message while compacting", nil, "", "", cliExec()); err != nil {
		t.Fatalf("send during compaction: %v", err)
	}

	// The same process must still own the conversation and be alive (not stopped and replaced).
	p2 := f.proc(id)
	if p2 == nil {
		t.Fatal("process disappeared after the send")
	}
	if p2 != p {
		t.Fatalf("the compacting process was replaced: old pid=%d new pid=%d", startedPID, p2.cmd.Process.Pid)
	}
	if !p2.alive() {
		t.Fatal("the retained compacting process is not alive")
	}
	select {
	case <-p2.exited:
		t.Fatal("the retained compacting process exited")
	default:
	}

	// The owner message was delivered to the retained process's stdin.
	cliWait(t, "owner message written to the compacting process", func() bool {
		return strings.Contains(f.file("stdin.jsonl"), "owner message while compacting")
	})

	// Exactly one spawn argv record: the stale-instructions restart path did not start a replacement process.
	if argv := f.file("cli-argv"); strings.Count(argv, "--session-id") != 1 {
		t.Fatalf("expected exactly one claude spawn, argv records:\n%s", argv)
	}

	// The compaction record is still running and the retained process still owns it; the sweep must not orphan it.
	if c := f.session(t, id).Compaction; c == nil || c.State != proto.CompactionRunning {
		t.Fatalf("compaction record after send = %+v, want running", c)
	}
	f.n.sweepCompactions()
	if c := f.session(t, id).Compaction; c == nil || c.State != proto.CompactionRunning {
		t.Fatalf("sweep ended the compaction the live process still owns: %+v", c)
	}
}
