// Running extension jobs under a fenced lease (#13402, design sections 7.4-7.8 and 18).
//
// The loop reconciles the declared jobs (schedules.go) and then calls runDue once per tick: it lists the stored
// rows, selects the ones that are due (a schedule pointer reached, or a leased occurrence whose lease ran out),
// keeps only keys the latest reconcile still knows as runnable jobs, and claims each under the store's row lock with
// a fresh random lease token. The claim's planner (schedule_plan.go) decides the occurrence: a fresh run, a durable
// retry with the same run id and the next attempt, a missed cron skip, or a crashed lease recorded interrupted.
//
// A claimed dispatch runs in its own goroutine (at most scheduleMostRunning across all extensions, at most one per
// job): it stamps the start and only calls `schedule.run` after StartExtensionScheduleRun confirms the lease token
// still fences the row. On a lost fence (the row deleted by an uninstall/rename, or the lease reclaimed) or a Start
// error, the program is never called and the attempt is finalized interrupted through the token-fenced Finish, which
// writes only while the token still matches. Separately, every scheduleJob is bound at reconcile to the exact
// effective manifest revision it was derived from: runDue re-validates that binding against the live EXACT registry
// slot (the enabled/problem/protocol/setup gates and presence of the schedule contribution) before the claim, and
// dispatch plus callProgram validate it again immediately before the call, capturing one runtime target and calling
// that same target. A contribution switch-off, an upgrade that replaces/drops the job, a disable/needs-setup change
// or a rename/uninstall committing in the reconcile→claim→call window therefore skips the claim or closes the
// claimed attempt interrupted without invoking the program (#23098 round-2 finding). A confirmed call goes to the
// extension's own program through the host process (which wakes an on_call program exactly like any other call), classifies the outcome into a stored record
// that keeps only an error code, asks planFinish for the durable retry delay, and finishes the run fenced by the
// lease token. A finish whose token no longer owns the row (a replaced manager, or a lease the next claim already
// took) writes nothing and the log marks the line `(lease lost)`. When the run's context is done (a planned stop),
// the finish uses a fresh two-second context so the lease is released at once instead of waiting out the
// three-minute lease. The loop and every dispatch are tracked by the scheduler's WaitGroup; Manager.Run stops
// admitting claims on shutdown and joins them through their fenced finishes before returning.
//
// Mesh members never claim: the same isMember gate the assistant's schedule loop uses.
package extmgr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
)

// scheduleRunMethod is the hub -> program method of the schedules point (schema/extension/schedule.schema.json). It
// is a named constant so the wire ratchet's literal-call rule sees no method string at a .Call site (guard rule 4).
const scheduleRunMethod = "schedule.run"

// scheduleFinishWriteBudget bounds the fenced finish write after the run's own context has ended (planned stop or
// test cancellation): the lease must be released promptly so the next manager retries at once, while a short
// budget still lets the record land.
const scheduleFinishWriteBudget = 2 * time.Second

// scheduleCallFunc performs one schedule.run for a claimed job. It returns the call error (nil on success) and
// whether the extension's target was replaced or the bound job became invalid while the run was being fenced, which
// scheduleOutcome treats as an interruption even when the call returned. Tests inject a fake; production uses
// scheduler.callProgram.
type scheduleCallFunc func(ctx context.Context, job scheduleJob, params wire.ScheduleRunParams) (err error, replaced bool)

// scheduleJobCurrent re-validates a job bound to the exact effective manifest revision reconcile captured, at the
// moment a claim is about to be taken (runDue) and again immediately before the program call (dispatch and
// callProgram). It returns the current exact registry snapshot when the bound revision is still the effective
// manifest for the same canonical exact id and every runnable gate holds and the job's contribution is still
// declared; otherwise nil.
//
// This closes the reconcile→runDue window the round-2 GPT finding identified: reconcile builds s.jobs from a
// snapshot and the loop calls runDue separately, so a contribution switched off, an upgrade that replaces or drops
// the job, a disable/needs-setup change, or a rename/uninstall that removes the exact id slot can commit in the
// gap. That change only queues a wake; the next reconcile (which pauses the row and rebuilds the map) runs after
// this tick's runDue, so trusting the stale map entry alone would claim the unpaused row and call the replaced
// runtime. Reading SnapshotExact — never Registry.Snapshot, which canonicalizes a committed rename's old-id alias
// to the successor — and comparing the bound manifest pointer makes the completed change visible here. The caller
// treats nil as "do not invoke the program; finalize the claimed occurrence interrupted" (or skip the claim).
func (s *scheduler) scheduleJobCurrent(ctx context.Context, job scheduleJob) *extension.Extension {
	ps := s.h.extensions
	if ps == nil || ps.reg == nil || job.manifest == nil {
		// No revision binding (a hand-seeded unit job): the map membership and the Start token fence still apply.
		return nil
	}
	p := ps.reg.SnapshotExact(job.ext)
	if p == nil || p.Record.ID != job.ext {
		// The exact slot is gone: an uninstall removed it, or a committed rename moved the canonical id to a
		// successor and the stale key is only an alias.
		return nil
	}
	if !p.Record.Enabled || p.Problem != "" || p.Manifest == nil || !p.Manifest.Runtime.SpeaksRPC() {
		return nil
	}
	if missing := ps.reg.Missing(ctx, p); len(missing) > 0 {
		return nil
	}
	if p.Manifest != job.manifest {
		// The effective manifest revision changed after reconcile: a contribution switch replaces it through
		// Manifest.Without, an upgrade/reinstall parses a new manifest, or a module/dormant rebuild did. The bound
		// job is stale even when the same contribution id happens to survive in the new revision.
		return nil
	}
	if !scheduleManifestDeclares(p.Manifest, job.item.ID.String()) {
		// Defense in depth: the bound pointer equality already implies this, but the semantic presence check is the
		// runnable gate design 7.1 states directly (the item is in the effective manifest's schedules).
		return nil
	}
	return p
}

// scheduleManifestDeclares reports whether m's effective schedules point still declares the contribution id.
func scheduleManifestDeclares(m *extension.Manifest, id string) bool {
	if m == nil {
		return false
	}
	for _, item := range m.Schedules() {
		if item.ID.String() == id {
			return true
		}
	}
	return false
}

// callProgram is the production schedule.run transport. It re-validates the reconcile-bound job immediately before
// the call, then resolves and captures the ONE live runtime target and calls that same target (the old code read
// the runtime twice and compared two possibly-different pointers around the call). A missing extension or process
// is host.ErrNotRunning, which the outcome classifier maps to skipped/unavailable (a durable job may retry). The
// target identity is compared after the call against the bound manifest revision and the captured hubExtension,
// exactly as routineTarget.current does: the effective manifest pointer changes on a contribution switch or
// upgrade, and the hubExtension pointer changes when the runtime is replaced.
func (s *scheduler) callProgram(ctx context.Context, job scheduleJob, params wire.ScheduleRunParams) (error, bool) {
	ps := s.h.extensions
	if ps == nil || ps.reg == nil {
		return host.ErrNotRunning, false
	}
	// Last-line revision fence at the transport: a state change in the claim→call gap invalidates the bound job and
	// the program must not be reached. Report replaced so scheduleOutcome records the attempt interrupted.
	if job.manifest != nil && s.scheduleJobCurrent(ctx, job) == nil {
		return nil, true
	}
	hp := ps.get(job.ext)
	if hp == nil || hp.proc == nil {
		return host.ErrNotRunning, false
	}
	boundManifest := job.manifest
	var raw json.RawMessage
	err := hp.proc.Call(ctx, scheduleRunMethod, params, &raw)

	after := ps.reg.SnapshotExact(job.ext)
	replaced := false
	switch {
	case after == nil:
		// The extension slot disappeared while the call ran (uninstall or rename).
		replaced = true
	case boundManifest != nil && after.Manifest != boundManifest:
		// The effective manifest was replaced relative to the reconcile revision (a contribution switch or upgrade).
		replaced = true
	case ps.get(job.ext) != hp:
		// The running runtime was replaced (process restart under a new hubExtension).
		replaced = true
	}
	return err, replaced
}

// runDue claims and dispatches every currently due job once. It returns quickly: each dispatch runs in its own
// goroutine and releases its per-key slot when the fenced finish has been written. The loop calls it right after
// reconcile on every tick; tests call it directly with an injected clock and store.
func (s *scheduler) runDue(ctx context.Context) {
	h := s.h
	if h == nil {
		return
	}
	// Design 7.8: a mesh member runs nothing, exactly like the assistant's scheduleLoop. Rows stay reconciled and
	// kept; after the hub leaves the group the missed-run rules apply.
	if h.isMember() {
		return
	}
	// A planned shutdown has begun: admit no new claims. Dispatches already launched are joined
	// by Manager.Run through waitRuns.
	if s.isStopping() {
		return
	}
	ss := s.storeFor(h)
	if ss == nil {
		return
	}
	now := s.now()
	rows, err := ss.ExtensionSchedules(ctx, "")
	if err != nil {
		h.logf("extension schedules: list rows for due claims: %v", err)
		return
	}
	loc := h.userLocation()
	for _, row := range rows {
		if s.isStopping() {
			return
		}
		key := row.ExtensionScheduleKey
		if !row.PausedAt.IsZero() {
			continue
		}
		// Due on the schedule pointer (a fresh occurrence or a finish-scheduled retry), or on an expired lease
		// (a crashed attempt the claim must record interrupted and possibly retry). The claim transaction repeats
		// the live-lease refusal against the database clock; this filter only avoids pointless claims.
		due := false
		if !row.NextDue.IsZero() && !row.NextDue.After(now) {
			due = true
		}
		if row.LeaseToken != "" && !row.LeaseUntil.IsZero() && !row.LeaseUntil.After(now) {
			due = true
		}
		if !due {
			continue
		}
		s.mu.Lock()
		job, known := s.jobs[key]
		s.mu.Unlock()
		// The job map is the latest reconcile's runnable set: a disabled, switched-off, needs-setup or dropped
		// job is paused by reconcile and absent from the map, so it is never claimed.
		if !known {
			continue
		}
		// Revision fence for the reconcile→runDue window (#23098 round-2 finding): the job is bound to the exact
		// effective manifest revision reconcile walked. If the registry committed a switch-off, upgrade/drop,
		// disable/setup change or rename/uninstall after that snapshot, the bound job no longer validates against
		// the live exact slot. Skip the claim without reserving a slot or invoking anything; the change's wake makes
		// the loop reconcile again immediately, which pauses the row (switch-off/drop/disable) or deletes it
		// (uninstall/rename). The next tick then sees the authoritative state.
		if job.manifest != nil && s.scheduleJobCurrent(ctx, job) == nil {
			continue
		}
		if !s.beginRunSlot(key) {
			// The global four-run budget is full or this key already has a run in flight. The next tick (or the
			// test driver) claims the rest as slots release.
			continue
		}
		tokenBytes := make([]byte, 16)
		if _, err := rand.Read(tokenBytes); err != nil {
			s.endRunSlot(key)
			h.logf("extension schedules: mint lease token for %s/%s: %v", key.Extension, key.Contribution, err)
			continue
		}
		token := hex.EncodeToString(tokenBytes)
		row2, dispatch, err := ss.ClaimExtensionSchedule(ctx, key, token, scheduleLease,
			planClaim(job.trigger, loc, newScheduleRunID))
		if err != nil {
			s.endRunSlot(key)
			h.logf("extension schedules: claim %s/%s: %v", key.Extension, key.Contribution, err)
			continue
		}
		if !dispatch {
			// The planner left the row unchanged or wrote a closed/skip decision without a lease (for example a
			// not-yet-due retry or a missed cron skip already committed by the claim).
			s.endRunSlot(key)
			continue
		}
		// Count the dispatch before launching so Manager.Run's shutdown Wait joins it. The Add
		// happens while the loop's own runWG item is still outstanding (or the test driver is
		// the caller), so Wait can never observe a zero counter that later gains an Add.
		s.runWG.Add(1)
		go s.dispatch(ctx, job, row2, token)
	}
}

// beginRunSlot reserves one of the at-most scheduleMostRunning global slots and the single per-key slot. It reports
// false when either budget is exhausted. The slot is released by dispatch's defer after the run is finished.
func (s *scheduler) beginRunSlot(key db.ExtensionScheduleKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inflight == nil {
		s.inflight = make(map[db.ExtensionScheduleKey]struct{})
	}
	if len(s.inflight) >= scheduleMostRunning {
		return false
	}
	if _, busy := s.inflight[key]; busy {
		return false
	}
	s.inflight[key] = struct{}{}
	return true
}

func (s *scheduler) endRunSlot(key db.ExtensionScheduleKey) {
	s.mu.Lock()
	delete(s.inflight, key)
	s.mu.Unlock()
}

// dispatch runs one claimed occurrence to its fenced finish. It is the only place a schedule.run call is made.
func (s *scheduler) dispatch(ctx context.Context, job scheduleJob, row db.ExtensionScheduleRow, token string) {
	// runWG.Done runs after endRunSlot (defers are LIFO): the per-key slot is released first,
	// then the lifecycle counter, so a shutdown Wait joins the fully finished dispatch.
	defer s.runWG.Done()
	key := row.ExtensionScheduleKey
	defer s.endRunSlot(key)
	h := s.h
	ss := s.storeFor(h)

	started := s.now()
	startOK, startErr := ss.StartExtensionScheduleRun(ctx, key, token, started)
	if startErr != nil {
		h.logf("extension schedules: start %s/%s run %s: %v", key.Extension, key.Contribution, row.RunID, startErr)
	}
	if startErr != nil || !startOK {
		// The lease fence was not confirmed. Never invoke the program: a stale scheduler that
		// lost its lease — the old row deleted during a rename while the id canonicalizes to the
		// successor, or an expired lease reclaimed by a replacement — must not make an
		// unleased, unrecorded call. Finalize the attempt as interrupted only while our token
		// still fences the row; the fenced Finish is a no-op when the row was deleted or the
		// token was replaced, and the competing transition owns the row.
		s.finishUncalledInterrupted(ctx, job, row, token, started)
		return
	}

	// Second revision fence, immediately before the call: the claim passed the pre-claim validation, but a
	// switch-off, upgrade/drop, disable/setup change or rename can commit in the claim→start gap (the Start hook
	// in tests reproduces it deterministically). Re-validate the exact bound revision against the live registry and
	// never reach the program when the job is no longer effective. The claimed occurrence is closed interrupted
	// through the token-fenced Finish; the following reconcile pauses/deletes the row and a durable retry is
	// suppressed by that non-runnable settle.
	if job.manifest != nil && s.scheduleJobCurrent(ctx, job) == nil {
		s.finishUncalledInterrupted(ctx, job, row, token, started)
		return
	}

	params := wire.ScheduleRunParams{
		Contribution: wire.ScheduleContributionID(job.item.ID.String()),
		Run:          row.RunID,
		Due:          row.RunDue,
		Attempt:      row.Attempt,
		Language:     string(h.userLang()),
		TimeZone:     h.userLocation().String(),
	}
	call := s.call
	if call == nil {
		call = s.callProgram
	}
	err, replaced := call(ctx, job, params)
	finished := s.now()

	status, skip, code := scheduleOutcome(err, replaced)
	s.mu.Lock()
	_, runnable := s.jobs[key]
	s.mu.Unlock()
	if !runnable && status == extwire.ExtensionScheduleRunStatusOk {
		// The job was disabled, switched off, removed or renamed while the call was in flight:
		// the latest reconcile removed it from the runnable map and the disable/delete
		// transition owns the row. The in-flight attempt is accounted interrupted (the slice's
		// "a run in flight finishes interrupted" acceptance) rather than a clean completion.
		status = extwire.ExtensionScheduleRunStatusInterrupted
	}
	retryAt := planFinish(job.trigger, status, skip, row.Attempt, runnable, finished)
	record := scheduleRecord(row.RunID, row.RunDue, started, finished, status, row.Attempt, code, skip)

	ok, finishErr := s.finishRun(ctx, ss, key, token, record, retryAt)
	if finishErr != nil {
		h.logf("extension schedules: finish %s/%s run %s: %v", key.Extension, key.Contribution, row.RunID, finishErr)
	}
	logScheduleVerdict(h, job, row, status, row.Attempt, started, finished, ok)
}

// finishUncalledInterrupted closes a claimed occurrence whose schedule.run was deliberately never invoked:
// StartExtensionScheduleRun did not confirm the lease token (a transient store error or a lost fence — the row
// deleted by an uninstall/rename, or the lease reclaimed), or the pre-call revision fence found the bound job no
// longer effective (a switch-off, upgrade/drop, disable/setup change or rename committed in the claim→call gap).
// It writes an interrupted record through the same token-fenced Finish: when the fence is still ours the record
// lands and the lease is released, with a durable retry planned per planFinish (the next reconcile's pause removes
// the job from the runnable map and cancels that retry); when the row was deleted or the lease reclaimed, Finish
// returns false and writes nothing.
func (s *scheduler) finishUncalledInterrupted(ctx context.Context, job scheduleJob, row db.ExtensionScheduleRow,
	token string, started time.Time) {
	key := row.ExtensionScheduleKey
	h := s.h
	ss := s.storeFor(h)
	finished := s.now()
	status := extwire.ExtensionScheduleRunStatusInterrupted
	// The call never reached the program; the record keeps the claim's run identity and the
	// short span from the dispatch start to this safe finalize.
	record := scheduleRecord(row.RunID, row.RunDue, started, finished, status, row.Attempt, "", "")
	s.mu.Lock()
	_, runnable := s.jobs[key]
	s.mu.Unlock()
	retryAt := planFinish(job.trigger, status, "", row.Attempt, runnable, finished)
	ok, finishErr := s.finishRun(ctx, ss, key, token, record, retryAt)
	if finishErr != nil {
		h.logf("extension schedules: finish %s/%s run %s: %v", key.Extension, key.Contribution, row.RunID, finishErr)
	}
	logScheduleVerdict(h, job, row, status, row.Attempt, started, finished, ok)
}

// finishRun writes the run record fenced by token. When the run's own context has ended (a
// planned stop or a canceled test context), the write runs on a detached context with a short
// budget so the lease is released at once instead of waiting out the three-minute lease; the
// caller's WaitGroup join in Manager.Run waits for this write to complete.
func (s *scheduler) finishRun(ctx context.Context, ss scheduleStore, key db.ExtensionScheduleKey, token string,
	record json.RawMessage, retryAt time.Time) (bool, error) {
	finishCtx := ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		finishCtx, cancel = context.WithTimeout(context.Background(), scheduleFinishWriteBudget)
		defer cancel()
	}
	return ss.FinishExtensionScheduleRun(finishCtx, key, token, record, retryAt)
}

// logScheduleVerdict writes the one verdict line per run with ids, state and the two latency
// numbers only. The call error's message is never logged: it may contain private extension
// text (design 7.5/13). finishOK is false when the token no longer owns the row.
func logScheduleVerdict(h *Manager, job scheduleJob, row db.ExtensionScheduleRow,
	status extwire.ExtensionScheduleRunStatus, attempt int, started, finished time.Time, finishOK bool) {
	startDelayMS := started.Sub(row.RunDue).Milliseconds()
	ranMS := finished.Sub(started).Milliseconds()
	leaseLost := ""
	if !finishOK {
		leaseLost = " (lease lost)"
	}
	h.logf("extension %s: schedule %s run %s %s attempt %d (start delay %d ms, ran %d ms)%s",
		job.ext, job.item.ID, row.RunID, status, attempt, startDelayMS, ranMS, leaseLost)
}
