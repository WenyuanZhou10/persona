// Running extension jobs under a fenced lease (#13402, design sections 7.4-7.8 and 18).
//
// The loop reconciles the declared jobs (schedules.go) and then calls runDue once per tick: it lists the stored
// rows, selects the ones that are due (a schedule pointer reached, or a leased occurrence whose lease ran out),
// keeps only keys the latest reconcile still knows as runnable jobs, and claims each under the store's row lock with
// a fresh random lease token. The claim's planner (schedule_plan.go) decides the occurrence: a fresh run, a durable
// retry with the same run id and the next attempt, a missed cron skip, or a crashed lease recorded interrupted.
//
// A claimed dispatch runs in its own goroutine (at most scheduleMostRunning across all extensions, at most one per
// job): it stamps the start, calls `schedule.run` on the extension's own program through the host process (which
// wakes an on_call program exactly like any other call), classifies the outcome into a stored record that keeps only
// an error code, asks planFinish for the durable retry delay, and finishes the run fenced by the lease token. A
// finish whose token no longer owns the row (a replaced manager, or a lease the next claim already took) writes
// nothing and the log marks the line `(lease lost)`. When the run's context is done (a planned stop), the finish uses
// a fresh two-second context so the lease is released at once instead of waiting out the three-minute lease.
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
	"github.com/nwverse/persona/server/internal/extension/host"
)

// scheduleRunMethod is the hub -> program method of the schedules point (schema/extension/schedule.schema.json). It
// is a named constant so the wire ratchet's literal-call rule sees no method string at a .Call site (guard rule 4).
const scheduleRunMethod = "schedule.run"

// scheduleFinishWriteBudget bounds the fenced finish write after the run's own context has ended (planned stop or
// test cancellation): the lease must be released promptly so the next manager retries at once, while a short
// budget still lets the record land.
const scheduleFinishWriteBudget = 2 * time.Second

// scheduleCallFunc performs one schedule.run for a claimed job. It returns the call error (nil on success) and
// whether the extension's target was replaced while the call ran (its effective manifest pointer or its running
// hubExtension changed), which scheduleOutcome treats as an interruption even when the call returned. Tests inject
// a fake; production uses scheduler.callProgram.
type scheduleCallFunc func(ctx context.Context, job scheduleJob, params wire.ScheduleRunParams) (err error, replaced bool)

// callProgram is the production schedule.run transport. It resolves the job's live process through the same
// extensions map the rest of the manager uses; a missing extension or process is host.ErrNotRunning, which the
// outcome classifier maps to skipped/unavailable (a durable job may retry). The target identity is compared before
// and after the call exactly as routineTarget.current does: the effective manifest pointer changes on a contribution
// switch or upgrade, and the hubExtension pointer changes when the runtime is replaced.
func (s *scheduler) callProgram(ctx context.Context, job scheduleJob, params wire.ScheduleRunParams) (error, bool) {
	ps := s.h.extensions
	if ps == nil || ps.reg == nil {
		return host.ErrNotRunning, false
	}
	beforeSnapshot := ps.reg.Snapshot(job.ext)
	var beforeManifest any
	if beforeSnapshot != nil {
		beforeManifest = beforeSnapshot.Manifest
	}
	beforeHP := ps.get(job.ext)

	hp := ps.get(job.ext)
	if hp == nil || hp.proc == nil {
		return host.ErrNotRunning, false
	}
	var raw json.RawMessage
	err := hp.proc.Call(ctx, scheduleRunMethod, params, &raw)

	afterSnapshot := ps.reg.Snapshot(job.ext)
	replaced := false
	switch {
	case afterSnapshot == nil:
		// The extension slot disappeared while the call ran (uninstall or rename).
		replaced = true
	case afterSnapshot.Manifest != beforeManifest:
		// The effective manifest was replaced (a contribution switch or an upgrade).
		replaced = true
	case ps.get(job.ext) != beforeHP:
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
	key := row.ExtensionScheduleKey
	defer s.endRunSlot(key)
	h := s.h
	ss := s.storeFor(h)

	started := s.now()
	if ok, err := ss.StartExtensionScheduleRun(ctx, key, token, started); err != nil {
		h.logf("extension schedules: start %s/%s run %s: %v", key.Extension, key.Contribution, row.RunID, err)
	} else if !ok {
		// The fence token is no longer the row's lease (a replaced manager or a lost race). The call still runs
		// only if this goroutine owns the claim; the finish below is fenced and will report lease lost.
		h.logf("extension schedules: start %s/%s run %s has no live fence", key.Extension, key.Contribution, row.RunID)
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
	retryAt := planFinish(job.trigger, status, skip, row.Attempt, runnable, finished)
	record := scheduleRecord(row.RunID, row.RunDue, started, finished, status, row.Attempt, code, skip)

	// A planned stop or a canceled test context ends the call with ctx done. Write the finish on a detached context
	// with a short budget so the lease is released (and a durable retry can start at once) instead of waiting out
	// the three-minute lease. A still-live ctx keeps the loop's background pool role and deadline behavior.
	finishCtx := ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		finishCtx, cancel = context.WithTimeout(context.Background(), scheduleFinishWriteBudget)
		defer cancel()
	}
	ok, finishErr := ss.FinishExtensionScheduleRun(finishCtx, key, token, record, retryAt)
	if finishErr != nil {
		h.logf("extension schedules: finish %s/%s run %s: %v", key.Extension, key.Contribution, row.RunID, finishErr)
	}

	// One verdict line per run with ids, state and the two latency numbers only. The call error's message is never
	// logged: it may contain private extension text (design 7.5/13).
	startDelayMS := started.Sub(row.RunDue).Milliseconds()
	ranMS := finished.Sub(started).Milliseconds()
	leaseLost := ""
	if !ok {
		leaseLost = " (lease lost)"
	}
	h.logf("extension %s: schedule %s run %s %s attempt %d (start delay %d ms, ran %d ms)%s",
		job.ext, job.item.ID, row.RunID, status, row.Attempt, startDelayMS, ranMS, leaseLost)
}
