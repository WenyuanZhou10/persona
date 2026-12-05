package assistant

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// Consecutive scheduled-run failures are told once per error, not once per run (#17289).
//
// A repeating task that keeps failing used to push "Scheduled task failed" after every run. The runs are all in the
// history, but the repeated push carried nothing new and could bury a changed error or a recovery. This book keeps the
// notification state apart from the history: the raw status, error and retry facts stay on each ScheduleRun; only the
// fingerprint, counters and the notifications still owed live here, in the optional assistant.failure_notices setting.
//
// The rules:
//
//   - Alerts are keyed by to-do identity when the task has one, otherwise by routine identity.
//   - The fingerprint normalizes volatile text (timestamps, request IDs, long numeric and hexadecimal IDs, durations,
//     case and whitespace) but keeps model IDs and meaningful status codes. The raw error is what history and the
//     alert carry.
//   - The first failure of a sequence alerts once its relay is durably kept or the hub accepts the push. Further
//     failures with the same fingerprint are recorded without another push while that alert was actually covered.
//   - A changed fingerprint alerts again, naming the previous fingerprint's run count and the total run count.
//   - A genuinely completed success after an alerted failure sequence owes one recovery notice with the total.
//   - Outcomes settle in run-start order, so an out-of-order watcher cannot announce a failure twice or a recovery
//     before an earlier run ended. A watcher that hits the existing 30-minute bound is abandoned, never a success.
//   - Delivery is retried by a 10-second sweeper, one attempt per sweep, with capped exponential backoff and at most
//     eight attempts. Pending outcomes and counters are persisted; a storage failure prefers another delivery over
//     silence, so a crash can duplicate a notice rather than lose one.
//
// One-off follow-ups, manual runs, unknown delivery and Facts/Report briefings keep their existing paths. Busy and
// readiness skips are not failures and do not end a sequence.

const (
	failureNoticeSweepInterval = 10 * time.Second
	failureNoticeMaxAttempts   = 8
	failureNoticeMaxDelay      = 5 * time.Minute
	failureNoticeMaxSequences  = 512
	failureNoticeMaxOutcomes   = 64
	failureNoticeSettledKeep   = 24 * time.Hour
)

const (
	failureNoticeFailure  = "failure"
	failureNoticeRecovery = "recovery"

	// failureNoticeAbandoned and failureNoticeNeutral are outcome statuses of this book only; they never enter run
	// history. They drop a pending outcome without counting it as success or failure.
	failureNoticeAbandoned = "abandoned"
	failureNoticeNeutral   = "neutral"
)

// failureNoticeBook is persisted as assistant.failure_notices. Everything here is notification bookkeeping; the run
// history remains the source of truth for what each run did.
type failureNoticeBook struct {
	// Sequences is the current failure sequence per task identity.
	Sequences map[string]*failureNoticeSequence `json:"sequences,omitempty"`
	// Outcomes are runs whose final outcome has not been applied yet, in run-start order. A watcher registers one
	// before it waits; an immediate pre-dispatch failure may add a ready one directly.
	Outcomes map[string][]failureNoticeOutcome `json:"outcomes,omitempty"`
	// Settled remembers run IDs already applied or abandoned, so a late duplicate cannot double-count a run.
	Settled map[string]time.Time `json:"settled,omitempty"`
}

type failureNoticeSequence struct {
	Fingerprint string                 `json:"fingerprint,omitempty"`
	Count       int                    `json:"count,omitempty"`   // failures in a row with Fingerprint
	Total       int                    `json:"total,omitempty"`   // consecutive failed runs in this sequence
	Alerted     bool                   `json:"alerted,omitempty"` // some failure notice in this sequence was delivered
	Pending     []failureNoticePending `json:"pending,omitempty"`
	UpdatedAt   time.Time              `json:"updated_at,omitempty"`
}

// failureNoticeOrigin is the task's source conversation at dispatch time. runTask may clear or replace the task's
// destination before a failure settles, so this snapshot travels with the run instead.
type failureNoticeOrigin struct {
	MachineID string
	SessionID string
}

type failureNoticeOutcome struct {
	Run             ScheduleRun `json:"run"`
	Of              time.Time   `json:"of,omitempty"` // run-start order; empty: Run.At, else RegisteredAt
	RegisteredAt    time.Time   `json:"registered_at,omitempty"`
	Space           string      `json:"space,omitempty"`
	OriginMachineID string      `json:"origin_machine_id,omitempty"`
	OriginSessionID string      `json:"origin_session_id,omitempty"` // the task's conversation, not the run's own
	Ready           bool        `json:"ready,omitempty"`
	Status          string      `json:"status,omitempty"` // failed / ok / abandoned / neutral
	Error           string      `json:"error,omitempty"`
	Covered         bool        `json:"covered,omitempty"` // an existing streak notice already told this failure
}

type failureNoticePending struct {
	ID              string      `json:"id"`
	Kind            string      `json:"kind"` // failure / recovery
	Fingerprint     string      `json:"fingerprint,omitempty"`
	PrevFingerprint string      `json:"prev_fingerprint,omitempty"`
	PrevCount       int         `json:"prev_count,omitempty"`
	Count           int         `json:"count,omitempty"` // recovery: the total failed runs
	Total           int         `json:"total,omitempty"` // failure: the current consecutive total
	Raw             string      `json:"raw,omitempty"`
	Run             ScheduleRun `json:"run"`
	Space           string      `json:"space,omitempty"`
	OriginMachineID string      `json:"origin_machine_id,omitempty"` // retained across retries, restarts and coalescing
	OriginSessionID string      `json:"origin_session_id,omitempty"`
	Attempts        int         `json:"attempts,omitempty"`
	NextAt          time.Time   `json:"next_at,omitempty"`
	CreatedAt       time.Time   `json:"created_at,omitempty"`
}

func (b *failureNoticeBook) init() {
	if b.Sequences == nil {
		b.Sequences = map[string]*failureNoticeSequence{}
	}
	if b.Outcomes == nil {
		b.Outcomes = map[string][]failureNoticeOutcome{}
	}
	if b.Settled == nil {
		b.Settled = map[string]time.Time{}
	}
}

// failureNoticeKey is a to-do's identity when the routine has one, so a to-do that moves between routines keeps one
// sequence; otherwise the routine's own identity. The key is a JSON object key in the saved book: a NUL separator
// marshals to \u0000, which PostgreSQL jsonb refuses (22P05), so nothing would ever be saved. The two prefixes
// differ, so ":" keeps them apart whatever the ID holds.
func failureNoticeKey(t Task) string {
	if id := strings.TrimSpace(t.TodoID); id != "" {
		return "todo:" + id
	}
	return "routine:" + t.ID
}

// failureNoticeTracked: only ordinary repeating runs join this book. One-offs, manual runs, page routines and
// Facts/Report briefings keep their existing notices; an unknown delivery keeps its baseline streak alert.
func failureNoticeTracked(t Task, run ScheduleRun) bool {
	return t.Repeat != repeatOnce && !run.Manual && !t.Facts && !t.Report && t.PageID == "" && !run.DeliveryUnknown
}

func failureNoticeOriginFor(t Task, run ScheduleRun) failureNoticeOrigin {
	if run.noticeOriginSet {
		return run.noticeOrigin
	}
	return failureNoticeOrigin{MachineID: t.MachineID, SessionID: t.SessionID}
}

// registerFailureNoticeRun records that a watched run exists, before its watcher can settle. It is idempotent.
func (s *Service) registerFailureNoticeRun(t Task, run ScheduleRun) {
	if !failureNoticeTracked(t, run) || run.ID == "" {
		return
	}
	s.sched.failureNoticeMu.Lock()
	defer s.sched.failureNoticeMu.Unlock()
	sc, err := s.lockedSchedule(context.Background())
	if err != nil {
		return
	}
	defer sc.mu.Unlock()
	now := s.failureNoticeNowTime().UTC()
	b := &sc.failureNotices
	b.init()
	changed := b.pruneLocked(now)
	key := failureNoticeKey(t)
	origin := failureNoticeOriginFor(t, run)
	outcomes := b.Outcomes[key]
	if !slices.ContainsFunc(outcomes, func(o failureNoticeOutcome) bool { return o.Run.ID == run.ID }) {
		of := run.of
		if of.IsZero() {
			of = run.At
		}
		outcomes = append(outcomes, failureNoticeOutcome{
			Run: run, Of: of, RegisteredAt: now, Space: t.Space,
			OriginMachineID: origin.MachineID, OriginSessionID: origin.SessionID,
		})
		b.Outcomes[key] = outcomes
		b.sortOutcomesLocked(key)
		changed = true
	}
	if changed {
		s.saveFailureNoticesLocked(sc)
	}
}

// settleFailureNoticeFailure applies a confirmed failed run and, when it is this sequence's first uncovered failure or
// a changed error, queues the notice. covered means an existing streak notice already told this failure.
func (s *Service) settleFailureNoticeFailure(ctx context.Context, t Task, run ScheduleRun, errText string, covered bool) {
	s.settleFailureNoticeOutcome(ctx, t, run, runFailed, errText, covered)
}

// settleFailureNoticeSuccess applies a genuinely completed success, owing one recovery after an alerted sequence.
func (s *Service) settleFailureNoticeSuccess(ctx context.Context, t Task, run ScheduleRun) {
	s.settleFailureNoticeOutcome(ctx, t, run, runOK, "", false)
}

// abandonFailureNoticeRun drops a watcher's pending outcome without counting it as success.
func (s *Service) abandonFailureNoticeRun(t Task, run ScheduleRun) {
	s.settleFailureNoticeOutcome(context.Background(), t, run, failureNoticeAbandoned, "", false)
}

// settleFailureNoticeNeutral drops a run that neither completed nor failed (NeedsYou, an unavailable session).
func (s *Service) settleFailureNoticeNeutral(t Task, run ScheduleRun) {
	s.settleFailureNoticeOutcome(context.Background(), t, run, failureNoticeNeutral, "", false)
}

func (s *Service) settleFailureNoticeOutcome(ctx context.Context, t Task, run ScheduleRun, status, errText string, covered bool) {
	if run.ID == "" {
		run.ID = "run_" + randomHex(8)
	}
	s.sched.failureNoticeMu.Lock()
	defer s.sched.failureNoticeMu.Unlock()
	sc, err := s.lockedSchedule(ctx)
	if err != nil {
		return
	}
	defer sc.mu.Unlock()
	now := s.failureNoticeNowTime().UTC()
	b := &sc.failureNotices
	b.init()
	changed := b.pruneLocked(now)
	key := failureNoticeKey(t)
	origin := failureNoticeOriginFor(t, run)
	alreadySettled := false
	if _, ok := b.Settled[run.ID]; ok {
		alreadySettled = true
	}
	if !alreadySettled {
		outcomes := b.Outcomes[key]
		i := slices.IndexFunc(outcomes, func(o failureNoticeOutcome) bool { return o.Run.ID == run.ID })
		if i < 0 {
			of := run.of
			if of.IsZero() {
				of = run.At
			}
			outcomes = append(outcomes, failureNoticeOutcome{
				Run: run, Of: of, RegisteredAt: now, Space: t.Space,
				OriginMachineID: origin.MachineID, OriginSessionID: origin.SessionID,
			})
			i = len(outcomes) - 1
		}
		o := &outcomes[i]
		before := *o
		o.Run = run
		o.Space = t.Space
		if o.OriginMachineID == "" {
			o.OriginMachineID = origin.MachineID
		}
		if o.OriginSessionID == "" {
			o.OriginSessionID = origin.SessionID
		}
		o.Status, o.Error, o.Covered, o.Ready = status, errText, covered, true
		if o.RegisteredAt.IsZero() {
			o.RegisteredAt = now
		}
		if *o != before {
			changed = true
		}
		b.Outcomes[key] = outcomes
		b.sortOutcomesLocked(key)
		changed = b.processReadyLocked(key, now) || changed
	}
	if changed {
		s.saveFailureNoticesLocked(sc)
	}
	s.deliverDueFailureNoticeLocked(ctx, sc, now)
}

// sweepFailureNotices applies persisted ready outcomes (a crash may have left some) and retries at most one due
// notification. now is the caller's clock, so tests do not sleep.
func (s *Service) sweepFailureNotices(ctx context.Context, now time.Time) bool {
	s.sched.failureNoticeMu.Lock()
	defer s.sched.failureNoticeMu.Unlock()
	sc, err := s.lockedSchedule(ctx)
	if err != nil {
		return false
	}
	defer sc.mu.Unlock()
	b := &sc.failureNotices
	b.init()
	now = now.UTC()
	changed := b.pruneLocked(now)
	for key := range b.Outcomes {
		changed = b.processReadyLocked(key, now) || changed
	}
	if changed {
		s.saveFailureNoticesLocked(sc)
	}
	return s.deliverDueFailureNoticeLocked(ctx, sc, now)
}

// deliverDueFailureNoticeLocked attempts one due notification. sc.mu is held on entry and on return. The caller holds
// failureNoticeMu, so settlements and attempts are serialized and an outcome cannot race a delivery.
func (s *Service) deliverDueFailureNoticeLocked(ctx context.Context, sc *schedule, now time.Time) bool {
	b := &sc.failureNotices
	key, pending, ok := b.dueLocked(now)
	if !ok {
		return false
	}
	sc.mu.Unlock()
	delivered := s.deliverFailureNotice(ctx, pending)
	sc.mu.Lock()
	changed := b.finishDeliveryLocked(key, pending.ID, delivered, s.failureNoticeNowTime().UTC())
	if changed {
		s.saveFailureNoticesLocked(sc)
	}
	return true
}

func (s *Service) deliverFailureNotice(ctx context.Context, p failureNoticePending) bool {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	t := Task{
		ID: p.Run.RefID, Title: p.Run.Title,
		MachineID: cmp.Or(p.OriginMachineID, p.Run.MachineID),
		SessionID: cmp.Or(p.OriginSessionID, p.Run.SessionID), Space: p.Space,
	}
	var m *Device
	if p.Run.MachineID != "" {
		if d, ok := s.device(dctx, p.Run.MachineID); ok {
			m = &d
		}
	}
	title, body, src := s.failureNoticeText(dctx, p)
	covered, err := s.deliverScheduleFailure(dctx, t, p.Run, m, title, body, src)
	if err != nil {
		s.logf("task %s run %s: failure notice not delivered: %v", p.Run.RefID, p.Run.ID, err)
	}
	return covered && err == nil
}

func (s *Service) failureNoticeText(ctx context.Context, p failureNoticePending) (title, body, src string) {
	l := s.lang(ctx)
	name := strings.TrimSpace(p.Run.Title)
	if name == "" {
		name = p.Run.RefID
	}
	if p.Kind == failureNoticeRecovery {
		return i18n.T(l, "assistant-schedule.run_recovered", i18n.Args{"name": name}),
			i18n.T(l, "assistant-schedule.run_recovered_body", i18n.Args{"count": p.Count}), cardScheduleRecovered
	}
	raw := strings.TrimSpace(p.Raw)
	if raw == "" {
		raw = i18n.T(l, "assistant-schedule.streak_unknown")
	}
	if p.PrevCount > 0 {
		raw = i18n.T(l, "assistant-schedule.run_failed_changed",
			i18n.Args{"previous": p.PrevCount, "total": p.Total}) + "\n" + raw
	}
	return i18n.T(l, "assistant-schedule.run_failed", i18n.Args{"name": name}), raw, cardScheduleFailed
}

// failureNoticeLoop retries owed notices even when no later run happens.
func (s *Service) failureNoticeLoop(ctx context.Context) {
	t := time.NewTicker(failureNoticeSweepInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweepFailureNotices(ctx, s.failureNoticeNowTime())
		}
	}
}

func (s *Service) failureNoticeNowTime() time.Time {
	if s.failureNoticeNow != nil {
		return s.failureNoticeNow()
	}
	return time.Now()
}

func (s *Service) saveFailureNoticesLocked(sc *schedule) {
	st := s.store()
	if st == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if cas, ok := st.(settingRevisionCAS); ok {
		base := sc.persistedNotices
		target := cloneFailureNoticeBook(sc.failureNotices)
		cur := target
		for range maxSettingCASAttempts {
			newRev, saved, err := cas.CompareSettingRevision(ctx, failureNoticesKey, sc.noticesRev, cur)
			if err != nil {
				s.observeStoreWriteErr(err)
				s.logf("save schedule failure notices: %v", err)
				return
			}
			if saved {
				sc.noticesRev = newRev
				sc.failureNotices = cur
				sc.persistedNotices = cloneFailureNoticeBook(cur)
				return
			}
			var fresh failureNoticeBook
			freshRev, _, err := cas.SettingWithRevision(ctx, failureNoticesKey, &fresh)
			if err != nil {
				s.logf("reload schedule failure notices after conflict: %v", err)
				return
			}
			cur = mergeFailureNoticeBookDelta(base, target, fresh)
			sc.noticesRev = freshRev
		}
		s.logf("save schedule failure notices: %v", errScheduleCASConflict)
		return
	}
	if err := st.PutSetting(ctx, failureNoticesKey, sc.failureNotices); err != nil {
		s.observeStoreWriteErr(err)
		// Keep the in-memory state and try again on the next change or sweep: a later duplicate is better than silence.
		s.logf("save schedule failure notices: %v", err)
		return
	}
	sc.persistedNotices = cloneFailureNoticeBook(sc.failureNotices)
}

func (b *failureNoticeBook) sortOutcomesLocked(key string) {
	outcomes := b.Outcomes[key]
	slices.SortStableFunc(outcomes, func(a, c failureNoticeOutcome) int {
		return cmp.Compare(failureNoticeOutcomeAt(a).UnixNano(), failureNoticeOutcomeAt(c).UnixNano())
	})
	b.Outcomes[key] = outcomes
}

func failureNoticeOutcomeAt(o failureNoticeOutcome) time.Time {
	if !o.Of.IsZero() {
		return o.Of
	}
	if !o.Run.At.IsZero() {
		return o.Run.At
	}
	if !o.RegisteredAt.IsZero() {
		return o.RegisteredAt
	}
	return time.Time{}
}

// failureNoticeOutcomeAgeAt is when the watcher's 30-minute bound started, which is not the run-start order: a run
// may start late (a catch-up, a long queue) with an Of far in the past.
func failureNoticeOutcomeAgeAt(o failureNoticeOutcome) time.Time {
	if !o.RegisteredAt.IsZero() {
		return o.RegisteredAt
	}
	return failureNoticeOutcomeAt(o)
}

// processReadyLocked applies the ready outcomes at the head of key's run-start order. A not-ready earlier run blocks
// later ones until it settles or the existing watcher bound expires. sc.mu is held.
func (b *failureNoticeBook) processReadyLocked(key string, now time.Time) bool {
	outcomes := b.Outcomes[key]
	changed := false
	for len(outcomes) > 0 {
		o := outcomes[0]
		if !o.Ready {
			if now.Sub(failureNoticeOutcomeAgeAt(o)) <= runWatchTimeout {
				break
			}
			// Its watcher is gone. It is neither a success nor a failure; later runs may settle.
			b.markSettledLocked(o.Run.ID, now)
			outcomes = outcomes[1:]
			changed = true
			continue
		}
		if b.outcomeOvertakesPendingLocked(key, o) {
			break
		}
		if b.applyOutcomeLocked(key, o, now) {
			changed = true
		}
		b.markSettledLocked(o.Run.ID, now)
		outcomes = outcomes[1:]
		changed = true
	}
	if len(outcomes) == 0 {
		delete(b.Outcomes, key)
	} else {
		b.Outcomes[key] = outcomes
	}
	return changed
}

// outcomeOvertakesPendingLocked holds a changed error or a success behind a failure alert that is queued but not
// delivered. Delivering first keeps the order the user sees: the first error, then the change or the recovery. A
// same-fingerprint failure only grows the pending alert's count and can pass.
func (b *failureNoticeBook) outcomeOvertakesPendingLocked(key string, o failureNoticeOutcome) bool {
	seq := b.Sequences[key]
	if seq == nil || failureNoticePendingOf(seq.Pending, failureNoticeFailure) == nil {
		return false
	}
	if o.Status == runOK {
		return true
	}
	return o.Status == runFailed && failureFingerprint(o.Error) != seq.Fingerprint
}

func (b *failureNoticeBook) markSettledLocked(runID string, now time.Time) {
	if runID == "" {
		return
	}
	b.Settled[runID] = now
}

func (b *failureNoticeBook) applyOutcomeLocked(key string, o failureNoticeOutcome, now time.Time) bool {
	switch o.Status {
	case runFailed:
		return b.applyFailureLocked(key, o, now)
	case runOK:
		return b.applySuccessLocked(key, o, now)
	default:
		return false
	}
}

func (b *failureNoticeBook) applyFailureLocked(key string, o failureNoticeOutcome, now time.Time) bool {
	seq := b.sequenceLocked(key)
	fp := failureFingerprint(o.Error)
	changedFingerprint := seq.Total > 0 && seq.Fingerprint != fp
	previousCount := 0
	if seq.Total == 0 || changedFingerprint {
		if changedFingerprint {
			previousCount = seq.Count
		}
		seq.Fingerprint, seq.Count = fp, 0
		// A new failure makes an undelivered recovery stale.
		seq.Pending = removeFailureNoticePending(seq.Pending, failureNoticeRecovery)
	}
	seq.Count++
	seq.Total++
	seq.UpdatedAt = now
	raw := clip(oneLine(o.Error), 300)
	if o.Covered {
		// The existing streak notice told the user, with this run's reason.
		seq.Alerted = true
		seq.Pending = removeFailureNoticePending(seq.Pending, failureNoticeFailure)
		return true
	}
	prevCount := 0
	if seq.Alerted && changedFingerprint {
		prevCount = previousCount
	}
	if pending := failureNoticePendingOf(seq.Pending, failureNoticeFailure); pending != nil {
		pending.Fingerprint, pending.PrevCount, pending.Total = fp, prevCount, seq.Total
		pending.Raw = raw
		pending.Run = o.Run
		pending.OriginMachineID = o.OriginMachineID
		pending.OriginSessionID = o.OriginSessionID
		return true
	}
	if seq.Alerted && !changedFingerprint {
		return true
	}
	seq.Pending = append(seq.Pending, failureNoticePending{
		ID: "fnt_" + randomHex(8), Kind: failureNoticeFailure, Fingerprint: fp, PrevCount: prevCount,
		Total: seq.Total, Raw: raw, Run: o.Run, Space: o.Space,
		OriginMachineID: o.OriginMachineID, OriginSessionID: o.OriginSessionID,
		NextAt: now, CreatedAt: now,
	})
	return true
}

func (b *failureNoticeBook) applySuccessLocked(key string, o failureNoticeOutcome, now time.Time) bool {
	seq := b.Sequences[key]
	if seq == nil || seq.Total == 0 {
		return false
	}
	total := seq.Total
	// The failure is over: an undelivered failure alert would only be stale now.
	seq.Pending = removeFailureNoticePending(seq.Pending, failureNoticeFailure)
	if seq.Alerted {
		seq.Pending = append(seq.Pending, failureNoticePending{
			ID: "fnt_" + randomHex(8), Kind: failureNoticeRecovery, Count: total, Run: o.Run,
			OriginMachineID: o.OriginMachineID, OriginSessionID: o.OriginSessionID, NextAt: now, CreatedAt: now,
		})
	}
	seq.Fingerprint, seq.Count, seq.Total, seq.Alerted = "", 0, 0, false
	seq.UpdatedAt = now
	if len(seq.Pending) == 0 {
		delete(b.Sequences, key)
	}
	return true
}

func (b *failureNoticeBook) sequenceLocked(key string) *failureNoticeSequence {
	seq := b.Sequences[key]
	if seq == nil {
		seq = &failureNoticeSequence{}
		b.Sequences[key] = seq
	}
	return seq
}

func failureNoticePendingOf(list []failureNoticePending, kind string) *failureNoticePending {
	for i := range list {
		if list[i].Kind == kind {
			return &list[i]
		}
	}
	return nil
}

func removeFailureNoticePending(list []failureNoticePending, kind string) []failureNoticePending {
	return slices.DeleteFunc(list, func(p failureNoticePending) bool { return p.Kind == kind })
}

// dueLocked picks at most one notification that is due, oldest first.
func (b *failureNoticeBook) dueLocked(now time.Time) (string, failureNoticePending, bool) {
	var bestKey string
	var best failureNoticePending
	var bestAt time.Time
	for key, seq := range b.Sequences {
		for _, p := range seq.Pending {
			if p.NextAt.After(now) {
				continue
			}
			if bestKey == "" || p.NextAt.Before(bestAt) ||
				(p.NextAt.Equal(bestAt) && p.CreatedAt.Before(best.CreatedAt)) ||
				(p.NextAt.Equal(bestAt) && p.CreatedAt.Equal(best.CreatedAt) && key < bestKey) {
				bestKey, best, bestAt = key, p, p.NextAt
			}
		}
	}
	return bestKey, best, bestKey != ""
}

// finishDeliveryLocked applies one attempt's result. A successful delivery marks the sequence covered; a failed one
// schedules the next attempt unless the eight-attempt bound is reached.
func (b *failureNoticeBook) finishDeliveryLocked(key, id string, delivered bool, now time.Time) bool {
	seq := b.Sequences[key]
	if seq == nil {
		return false
	}
	i := slices.IndexFunc(seq.Pending, func(p failureNoticePending) bool { return p.ID == id })
	if i < 0 {
		return false
	}
	if delivered {
		p := seq.Pending[i]
		seq.Pending = slices.Delete(seq.Pending, i, i+1)
		if p.Kind == failureNoticeFailure {
			seq.Alerted = true
		}
		seq.UpdatedAt = now
		if len(seq.Pending) == 0 && seq.Total == 0 {
			delete(b.Sequences, key)
		}
		return true
	}
	p := &seq.Pending[i]
	p.Attempts++
	if p.Attempts >= failureNoticeMaxAttempts {
		seq.Pending = slices.Delete(seq.Pending, i, i+1)
	} else {
		p.NextAt = now.Add(failureNoticeBackoff(p.Attempts))
	}
	seq.UpdatedAt = now
	return true
}

func failureNoticeBackoff(attempts int) time.Duration {
	d := failureNoticeSweepInterval
	for i := 1; i < attempts; i++ {
		d *= 2
		if d >= failureNoticeMaxDelay {
			return failureNoticeMaxDelay
		}
	}
	return d
}

// pruneLocked drops abandoned watcher outcomes, old settled IDs and sequence records that carry nothing. sc.mu is
// held.
func (b *failureNoticeBook) pruneLocked(now time.Time) bool {
	changed := false
	for key, outcomes := range b.Outcomes {
		kept := outcomes[:0]
		for _, o := range outcomes {
			if !o.Ready && now.Sub(failureNoticeOutcomeAgeAt(o)) > runWatchTimeout {
				b.markSettledLocked(o.Run.ID, now)
				changed = true
				continue
			}
			kept = append(kept, o)
		}
		if len(kept) == 0 {
			delete(b.Outcomes, key)
		} else {
			b.Outcomes[key] = kept
		}
	}
	for id, at := range b.Settled {
		if now.Sub(at) > failureNoticeSettledKeep {
			delete(b.Settled, id)
			changed = true
		}
	}
	if len(b.Settled) > failureNoticeMaxSequences*4 {
		for id := range b.Settled {
			delete(b.Settled, id)
			changed = true
			if len(b.Settled) <= failureNoticeMaxSequences*4 {
				break
			}
		}
	}
	for key, seq := range b.Sequences {
		if len(seq.Pending) == 0 && seq.Total == 0 && now.Sub(seq.UpdatedAt) > failureNoticeSettledKeep {
			delete(b.Sequences, key)
			changed = true
		}
	}
	if len(b.Sequences) > failureNoticeMaxSequences {
		for key, seq := range b.Sequences {
			if len(seq.Pending) != 0 || seq.Total != 0 {
				continue
			}
			delete(b.Sequences, key)
			changed = true
			if len(b.Sequences) <= failureNoticeMaxSequences {
				break
			}
		}
	}
	for key, outcomes := range b.Outcomes {
		if len(outcomes) <= failureNoticeMaxOutcomes {
			continue
		}
		for len(outcomes) > failureNoticeMaxOutcomes {
			o := outcomes[0]
			if o.Ready {
				break // the processing pass is about to apply it
			}
			b.markSettledLocked(o.Run.ID, now)
			outcomes = outcomes[1:]
			changed = true
		}
		b.Outcomes[key] = outcomes
	}
	return changed
}

var (
	failureTimestampRE = lazyre.New(`\b\d{4}-\d{2}-\d{2}[t ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:z|[+-]\d{2}:?\d{2})?\b`)
	failureDateRE      = lazyre.New(`\b\d{4}-\d{2}-\d{2}\b`)
	failureRequestIDRE = lazyre.New(`\b(?:request|req|trace|span|correlation|conversation|session|run|message|event|job|task)[-_ ]?id\s*[:=]\s*[a-z0-9._-]+`)
	failureUUIDRE      = lazyre.New(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	failureHexRE       = lazyre.New(`\b0x[0-9a-f]{6,}\b|\b[0-9a-f]{16,}\b`)
	failureDurationRE  = lazyre.New(`\b\d+(?:\.\d+)?\s*(?:ns|us|µs|ms|s|sec|secs|second|seconds|m|min|mins|minute|minutes|h|hr|hrs|hour|hours)\b`)
	failureLongIDRE    = lazyre.New(`\b\d{6,}\b`)
	failureModelRE     = lazyre.New(`\b[a-z][a-z0-9._/:@-]*(?:-|\.)[a-z0-9._/:@-]*\d[a-z0-9._/:@-]*\b`)
)

// failureFingerprint normalizes the volatile parts of an error so the same underlying failure has one identity. It
// never changes what the run history or the alert says.
func failureFingerprint(text string) string {
	sum := sha256.Sum256([]byte(normalizeFailureText(text)))
	return hex.EncodeToString(sum[:16])
}

func normalizeFailureText(text string) string {
	s := strings.ToLower(text)
	s = failureRequestIDRE.ReplaceAllString(s, "<request-id>")
	s = failureUUIDRE.ReplaceAllString(s, "<uuid>")
	s = failureHexRE.ReplaceAllString(s, "<hex-id>")
	// A model id's date or numeric suffix is meaningful. Protect tokens that look like one before dates and long
	// numbers are folded.
	var models []string
	s = failureModelRE.ReplaceAllStringFunc(s, func(token string) string {
		models = append(models, token)
		return fmt.Sprintf("\x00%d\x00", len(models)-1)
	})
	s = failureTimestampRE.ReplaceAllString(s, "<timestamp>")
	s = failureDateRE.ReplaceAllString(s, "<date>")
	s = failureDurationRE.ReplaceAllString(s, "<duration>")
	s = failureLongIDRE.ReplaceAllString(s, "<id>")
	for i, model := range models {
		s = strings.ReplaceAll(s, fmt.Sprintf("\x00%d\x00", i), model)
	}
	return strings.Join(strings.Fields(s), " ")
}
