package node

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

const codexTaskSyncTimeout = 5 * time.Second

// rememberTasks preserves the inventory for the next node connection.
func (n *Node) rememberTasks(id string, tasks []string) {
	n.mu.Lock()
	process := n.procs[id]
	n.mu.Unlock()
	n.state.update(id, backgroundTaskState(process, tasks))
}

func backgroundTaskState(process *assistantProc, tasks []string) func(*sessionState) bool {
	return func(st *sessionState) bool {
		cwd, launcher := st.Cwd, st.Launcher
		if process != nil {
			st.Cwd = cmp.Or(st.Cwd, process.cwd)
			st.Launcher = cmp.Or(st.Launcher, process.launcher)
		}
		if slices.Equal(st.Tasks, tasks) && st.Cwd == cwd && st.Launcher == launcher {
			return false
		}
		st.Tasks = tasks
		return true
	}
}

func (p *assistantProc) forgetTaskInventory() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.forgetTaskInventoryLocked()
}

func (p *assistantProc) forgetTaskInventoryLocked() {
	p.tasks = nil
	p.invalidateUpdateTasksLocked()
}

// updateTaskInventory orders writes with persistMu, Node.mu, keeper.mu, then assistantProc.mu.
// The callback can mutate the exact process while it belongs to the Node or keeper.
func (c *codexConn) updateTaskInventory(change func(*Node, bool, bool) bool) {
	p := c.p
	for {
		n := p.ownerOr(c.n)
		n.state.persistMu.Lock()
		n.mu.Lock()
		current := n.procs[p.id] == p
		keeper := n.keeper
		if keeper != nil {
			keeper.mu.Lock()
		}
		p.mu.Lock()
		sameOwner := p.ownerOr(c.n) == n
		kept := !current && keeper != nil && keeper.procs[p.id] == p
		save := sameOwner && change(n, current, kept)
		tasks := p.tasks
		p.mu.Unlock()
		if keeper != nil {
			keeper.mu.Unlock()
		}
		n.mu.Unlock()
		if save {
			n.state.updatePersistLocked(p.id, backgroundTaskState(p, tasks))
		}
		n.state.persistMu.Unlock()
		if sameOwner {
			return
		}
	}
}

// requestTaskSync schedules one reader and coalesces triggers into a trailing
// read. The shared completion closes once the worker has drained those triggers.
func (c *codexConn) requestTaskSync() <-chan struct{} {
	return c.scheduleTaskSync(true)
}

func (c *codexConn) scheduleTaskSync(supersede bool) <-chan struct{} {
	p := c.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped.Load() {
		return nil
	}
	if p.tasksSyncDone == nil {
		p.tasksSyncDone = make(chan struct{})
		go c.runTaskSync()
	} else {
		p.tasksSyncAgain = true
		if supersede {
			p.tasksRevision++
		}
	}
	return p.tasksSyncDone
}

// syncTasks reports whether the inventory was observed and no sync worker was in flight when it checked.
// Callers deciding whether they can stop the process must recheck tasksObserved, tasksSyncDone and len(p.tasks) under p.mu.
func (c *codexConn) syncTasks(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return false
	}
	return c.waitTaskSync(ctx, c.requestTaskSync())
}

func (c *codexConn) waitTaskSync(ctx context.Context, done <-chan struct{}) bool {
	if done == nil {
		return false
	}
	select {
	case <-done:
		c.p.mu.Lock()
		defer c.p.mu.Unlock()
		return ctx.Err() == nil && c.p.tasksObserved && c.p.tasksSyncDone == nil
	case <-ctx.Done():
		return false
	}
}

func (p *assistantProc) refreshCodexTasksForRetire(ctx context.Context) {
	p.mu.Lock()
	done := p.tasksSyncDone
	refresh := p.cx != nil && p.alive() && !p.busy && !p.compacting && !p.manual && !p.tasksEmptyLocked()
	p.mu.Unlock()
	if !refresh {
		return
	}
	if done != nil {
		p.cx.waitTaskSync(ctx, done)
	} else {
		p.cx.syncTasks(ctx)
	}
}

func (c *codexConn) runTaskSync() {
	p := c.p
	p.mu.Lock()
	for !p.stopped.Load() {
		revision := p.tasksRevision
		p.tasksSyncAgain = false
		p.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), codexTaskSyncTimeout)
		tasks, err := c.readBackgroundTasks(ctx)
		cancel()
		c.commitTaskSync(revision, tasks, err)
		p.mu.Lock()
		if !p.tasksSyncAgain {
			break
		}
	}
	close(p.tasksSyncDone)
	p.tasksSyncDone, p.tasksSyncAgain = nil, false
	p.mu.Unlock()
}

func (c *codexConn) commitTaskSync(revision uint64, tasks []string, err error) {
	p := c.p
	committed := false
	c.updateTaskInventory(func(_ *Node, current, kept bool) bool {
		if !(current || kept) || p.stopped.Load() || p.tasksRevision != revision || p.tasksCleaning != 0 || p.taskStopPending {
			return false
		}
		committed = true
		p.tasksObserved = err == nil
		p.tasksRevision++
		if err == nil {
			p.tasks = tasks
		}
		return current && err == nil
	})
	if committed && err != nil && !errors.Is(err, context.Canceled) {
		c.p.ownerOr(c.n).logger.Printf("assistant codex %s: list background terminals: %v", short(c.p.id), err)
	}
}

// recordBackgroundTasks preserves the difference between an explicit empty
// runtime event and an absent, null or malformed list. Unknown evidence keeps
// existing task descriptions, so it cannot erase visible active work.
func (p *assistantProc) recordBackgroundTasks(raw json.RawMessage) ([]string, error) {
	var event *[]*struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(raw, &event); err != nil || event == nil {
		p.invalidateUpdateTasks()
		return nil, errors.New("explicit background task list unavailable")
	}
	tasks := make([]string, 0, len(*event))
	for _, item := range *event {
		if item == nil {
			p.invalidateUpdateTasks()
			return nil, errors.New("background task entry is not an object")
		}
		tasks = append(tasks, item.Description)
	}
	p.mu.Lock()
	p.tasks, p.tasksObserved = tasks, true
	p.tasksRevision++
	p.lastActive = time.Now()
	p.mu.Unlock()
	return tasks, nil
}

func (p *assistantProc) invalidateUpdateTasks() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.invalidateUpdateTasksLocked()
}

func (p *assistantProc) invalidateUpdateTasksLocked() {
	p.tasksObserved = false
	p.tasksRevision++
}

func (p *assistantProc) tasksEmptyLocked() bool {
	return p.tasksObserved && len(p.tasks) == 0 && p.tasksSyncDone == nil
}

func (p *assistantProc) observedUpdateTasks() ([]string, uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.tasksObserved {
		return nil, p.tasksRevision, errors.New("runtime background inventory has not been explicitly observed")
	}
	return slices.Clone(p.tasks), p.tasksRevision, nil
}

// claudeTasksSnapshotWait bounds the wait for the task list that follows a repeated initialize's success.
const claudeTasksSnapshotWait = 2 * time.Second

// syncClaudeTasks asks a running Claude process for its background tasks when it has reported none (#3495). Claude
// Code sends background_tasks_changed only when the set changes, never at start, and answers a repeated initialize
// control request with the current set right behind its success, an empty one included (its schema; 2.1.311). The
// node sends no initialize of its own, so the first one here is not a repeat: it asks twice. A CLI that predates the
// snapshot sends nothing, which leaves the set unknown.
func (p *assistantProc) syncClaudeTasks(ctx context.Context) {
	if p.stdin == nil || !p.alive() {
		return // no process to ask
	}
	for range 2 {
		p.mu.Lock()
		observed, revision := p.tasksObserved, p.tasksRevision
		p.mu.Unlock()
		if observed {
			return
		}
		if err := p.control(ctx, map[string]any{"subtype": "initialize"}); err != nil {
			return
		}
		deadline := time.Now().Add(claudeTasksSnapshotWait)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			p.mu.Lock()
			changed := p.tasksRevision != revision
			p.mu.Unlock()
			if changed {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// refreshClaudeTaskInventory forces a fresh background-task inventory from a running Claude process even when an
// earlier (possibly stale) non-empty list was observed. It is the #20009 escape for an idle resident whose task list
// lingers after its tasks finished (the clearing background_tasks_changed event was missed in a long-lived
// conversation): the initialize control makes Claude report the current set, an empty list included. A control
// failure or a CLI that cannot answer leaves the recorded list untouched, so callers conservatively keep protecting
// it. Returns the number of tasks recorded after the refresh.
func (p *assistantProc) refreshClaudeTaskInventory(ctx context.Context) int {
	if p.stdin == nil || !p.alive() {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.tasks)
	}
	for range 2 {
		p.mu.Lock()
		revision := p.tasksRevision
		p.mu.Unlock()
		// The control answer itself is enough for a CLI that pushes the inventory as a system event right after;
		// wait briefly for that event to be read and recorded.
		if err := p.control(ctx, map[string]any{"subtype": "initialize"}); err != nil {
			break
		}
		deadline := time.Now().Add(claudeTasksSnapshotWait)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			p.mu.Lock()
			changed := p.tasksRevision != revision
			p.mu.Unlock()
			if changed {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.tasks)
}

// categoriesIdleRecycleAllowed reports whether a categories-stale resident process has no turn/compaction/queued
// input running and its explicitly reported background-task inventory is now empty after a fresh sync, so replacing
// it with a process that carries the new PERSONA_CATEGORIES loses no active work (#20009). It must be called outside
// p.mu (the inventory refresh performs control RPCs and takes p.mu itself). A task list that was never explicitly
// observed (or is empty) is left to the ordinary active decision: the #13246 guard seeds task fields directly in
// tests and must not trigger a probe or recycle.
func (n *Node) categoriesIdleRecycleAllowed(ctx context.Context, p *assistantProc) bool {
	p.mu.Lock()
	idle := !p.busy && !p.compacting && !p.manual && !slices.ContainsFunc(p.written, p.holdsLocked)
	agent := p.agent
	observed := p.tasksObserved
	hasTasks := len(p.tasks) > 0
	p.mu.Unlock()
	if !idle || agent != "claude" || !hasTasks || !observed {
		return false
	}
	return p.refreshClaudeTaskInventory(ctx) == 0
}
