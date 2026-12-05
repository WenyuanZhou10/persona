package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The Postgres-backed runner tests (#13402, slice T13402-9) exercise the real *db.DB lease store with two
// schedulers on one database and the crash/lease-expiry path. They skip without PERSONA_TEST_DATABASE_URL; the
// extmgr TestMain's dbtest.Main points that variable at a throwaway migrated database for the test binary.

func schedulePGURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	return url
}

func openSchedulePG(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(context.Background(), schedulePGURL(t), db.ManagerSet)
	if err != nil {
		t.Fatalf("open schedule Postgres store: %v", err)
	}
	t.Cleanup(d.Close)
	return d
}

func schedulePGRow(t *testing.T, d *db.DB, key db.ExtensionScheduleKey) db.ExtensionScheduleRow {
	t.Helper()
	rows, err := d.ExtensionSchedules(context.Background(), key.Extension)
	if err != nil {
		t.Fatalf("list pg schedule rows for %s: %v", key.Extension, err)
	}
	for _, row := range rows {
		if row.Contribution == key.Contribution {
			return row
		}
	}
	t.Fatalf("pg schedule row %+v not found", key)
	return db.ExtensionScheduleRow{}
}

func schedulePGRecordCount(t *testing.T, row db.ExtensionScheduleRow) int {
	t.Helper()
	var records []json.RawMessage
	if err := json.Unmarshal(row.Runs, &records); err != nil {
		t.Fatalf("unmarshal pg runs %s: %v", row.Runs, err)
	}
	return len(records)
}

// TestSchedulePGTwoSchedulersOncePerRun is the database counterpart of
// TestScheduleTwoSchedulersSharedStoreOncePerRun: two schedulers share one *db.DB and drive 20 forced occurrences
// with an injected call func. The row lock and lease token make the two claimants serialize, so every run id is
// dispatched exactly once.
func TestSchedulePGTwoSchedulersOncePerRun(t *testing.T) {
	d := openSchedulePG(t)
	ctx := context.Background()
	const n = scheduleRaceJobCount
	base := time.Now().Add(-time.Minute).UTC()
	keys := make([]db.ExtensionScheduleKey, n)
	for i := 0; i < n; i++ {
		key := db.ExtensionScheduleKey{Extension: fmt.Sprintf("pg-two-%02d", i), Contribution: "job"}
		keys[i] = key
		if err := d.ArmExtensionSchedule(ctx, db.ExtensionScheduleRow{
			ExtensionScheduleKey: key, InstalledAt: base, Trigger: "every:5", NextDue: base,
		}); err != nil {
			t.Fatalf("arm %s: %v", key.Extension, err)
		}
	}

	h := newTestManager(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	mkScheduler := func() *scheduler {
		s := newScheduler(h)
		s.setStore(d)
		s.now = time.Now
		return s
	}
	s1, s2 := mkScheduler(), mkScheduler()
	trig := scheduleTrigger{every: 5}
	item := wire.ScheduleItem{ID: "job", EveryMinutes: 5}
	for _, key := range keys {
		seedSchedulerJob(s1, key, trig, item)
		seedSchedulerJob(s2, key, trig, item)
	}

	var callMu sync.Mutex
	var calls []wire.ScheduleRunParams
	fakeCall := func(_ context.Context, _ scheduleJob, p wire.ScheduleRunParams) (error, bool) {
		callMu.Lock()
		calls = append(calls, p)
		callMu.Unlock()
		return nil, false
	}
	s1.call = fakeCall
	s2.call = fakeCall

	driverDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.Now().Add(30 * time.Second)
		for {
			s1.runDue(ctx)
			s2.runDue(ctx)
			callMu.Lock()
			got := len(calls)
			callMu.Unlock()
			if got == n && s1.scheduleInflight() == 0 && s2.scheduleInflight() == 0 {
				close(driverDone)
				return
			}
			if time.Now().After(deadline) {
				close(driverDone)
				return
			}
			select {
			case <-ticker.C:
			}
		}
	}()
	waitScheduleTestDone(t, driverDone, "two PG schedulers driving 20 occurrences")

	callMu.Lock()
	gotCalls := append([]wire.ScheduleRunParams(nil), calls...)
	callMu.Unlock()
	if len(gotCalls) != n {
		t.Fatalf("PG injected calls = %d, want %d", len(gotCalls), n)
	}
	seen := make(map[string]int, n)
	for _, p := range gotCalls {
		seen[p.Run]++
		if p.Attempt != 1 || p.Language != "en" || p.TimeZone != "UTC" || p.Contribution != "job" {
			t.Fatalf("PG dispatch params wrong: %+v", p)
		}
	}
	if len(seen) != n {
		t.Fatalf("distinct PG run ids = %d, want %d", len(seen), n)
	}
	for runID, count := range seen {
		if count != 1 {
			t.Fatalf("PG run id %s dispatched %d times", runID, count)
		}
	}
	for _, key := range keys {
		row := schedulePGRow(t, d, key)
		recs := scheduleDecodeRecords(t, row.Runs)
		if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusOk || recs[0].Attempt != 1 {
			t.Fatalf("PG row %s/%s history = %s", key.Extension, key.Contribution, row.Runs)
		}
	}
}

// A claimed occurrence whose manager dies without finishing (the claim is abandoned) and whose lease is then
// expired in SQL is discovered by the next claim as a crash: the crashed attempt is recorded interrupted, and a
// durable job is re-dispatched with the SAME run id at attempt 2.
func TestSchedulePGCrashExpiredLeaseRetriesSameRun(t *testing.T) {
	d := openSchedulePG(t)
	url := schedulePGURL(t)
	ctx := context.Background()
	key := db.ExtensionScheduleKey{Extension: "pg-crash-durable", Contribution: "job"}
	base := time.Now().Add(-time.Minute).UTC()
	if err := d.ArmExtensionSchedule(ctx, db.ExtensionScheduleRow{
		ExtensionScheduleKey: key, InstalledAt: base, Trigger: "every:5", NextDue: base,
	}); err != nil {
		t.Fatal(err)
	}
	trig := scheduleTrigger{every: 5, durable: true}

	// Simulate a manager that claimed the occurrence under token dead-token-1 and then crashed before Start/Finish.
	claimed, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "dead-token-1", scheduleLease,
		planClaim(trig, time.UTC, newScheduleRunID))
	if err != nil || !dispatch {
		t.Fatalf("crash setup claim: dispatch=%v err=%v row=%+v", dispatch, err, claimed)
	}
	runID := claimed.RunID
	if runID == "" || claimed.Attempt != 1 || claimed.LeaseToken != "dead-token-1" {
		t.Fatalf("crash setup claim row wrong: %+v", claimed)
	}

	// Expire the lease on the database clock, exactly as the three-minute lease does after a crash.
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect raw pg: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `UPDATE extension_schedules SET lease_until = now() - interval '1 second'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution); err != nil {
		t.Fatalf("expire lease in SQL: %v", err)
	}

	h := newTestManager(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s := newScheduler(h)
	s.setStore(d)
	s.now = time.Now
	seedSchedulerJob(s, key, trig, wire.ScheduleItem{ID: "job", EveryMinutes: 5, Durable: true})

	var callMu sync.Mutex
	var calls []wire.ScheduleRunParams
	s.call = func(_ context.Context, _ scheduleJob, p wire.ScheduleRunParams) (error, bool) {
		callMu.Lock()
		calls = append(calls, p)
		callMu.Unlock()
		return nil, false
	}

	s.runDue(ctx)
	waitLong(t, "the expired-lease crash record and durable redispatch", func() bool {
		row := schedulePGRow(t, d, key)
		return schedulePGRecordCount(t, row) >= 2 && row.LeaseToken == "" && s.scheduleInflight() == 0
	})

	row := schedulePGRow(t, d, key)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 2 {
		t.Fatalf("crash row history = %s", row.Runs)
	}
	// Newest first: the redispatch's ok finish (attempt 2), then the crash record for attempt 1.
	okRec, crashRec := recs[0], recs[1]
	if okRec.Run != extwire.ExtensionScheduleRunID(runID) || okRec.Attempt != 2 ||
		okRec.Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("redispatch record = %+v, want ok attempt 2 of %s", okRec, runID)
	}
	if crashRec.Run != extwire.ExtensionScheduleRunID(runID) || crashRec.Attempt != 1 ||
		crashRec.Status != extwire.ExtensionScheduleRunStatusInterrupted || crashRec.SkipReason != "" {
		t.Fatalf("crash record = %+v, want interrupted attempt 1 of %s", crashRec, runID)
	}
	// The crashed manager never stamped a start or a finish, so the crash record carries no timing (the outage
	// length must not be fabricated).
	if !crashRec.Started.IsZero() || !crashRec.Finished.IsZero() || crashRec.StartDelayMs != nil || crashRec.DurationMs != nil {
		t.Fatalf("crash record must omit timing: %+v", crashRec)
	}

	callMu.Lock()
	gotCalls := append([]wire.ScheduleRunParams(nil), calls...)
	callMu.Unlock()
	if len(gotCalls) != 1 {
		t.Fatalf("redispatch calls = %d, want 1", len(gotCalls))
	}
	if gotCalls[0].Run != runID || gotCalls[0].Attempt != 2 {
		t.Fatalf("redispatch params = %+v, want run %s attempt 2", gotCalls[0], runID)
	}
}

// TestSchedulePGStartFenceLostAfterDeleteMakesNoCall is the database counterpart of
// TestScheduleRunStartFenceLostAfterDeleteMakesNoCall: the claim takes the lease on the real
// extension_schedules row, then a rename/uninstall deletes the row before Start stamps the fence.
// The dispatch must not call schedule.run and its token-fenced finalize writes nothing.
func TestSchedulePGStartFenceLostAfterDeleteMakesNoCall(t *testing.T) {
	d := openSchedulePG(t)
	ctx := context.Background()
	key := db.ExtensionScheduleKey{Extension: "pg-fence-delete", Contribution: "job"}
	base := time.Now().Add(-time.Minute).UTC()
	if err := d.ArmExtensionSchedule(ctx, db.ExtensionScheduleRow{
		ExtensionScheduleKey: key, InstalledAt: base, Trigger: "every:5", NextDue: base,
	}); err != nil {
		t.Fatal(err)
	}

	h := newTestManager(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s := newScheduler(h)
	s.now = time.Now
	trig := scheduleTrigger{every: 5}
	seedSchedulerJob(s, key, trig, wire.ScheduleItem{ID: "job", EveryMinutes: 5})

	race := &scheduleStartHookStore{
		scheduleStore: d,
		beforeStart: func(k db.ExtensionScheduleKey, _ string) {
			if err := d.DeleteExtensionSchedules(ctx, k.Extension); err != nil {
				t.Errorf("delete race row in PG: %v", err)
			}
		},
	}
	s.setStore(race)
	var calls atomic.Int32
	s.call = func(context.Context, scheduleJob, wire.ScheduleRunParams) (error, bool) {
		calls.Add(1)
		return nil, false
	}

	s.runDue(ctx)
	waitScheduleDispatchIdle(t, s, race)

	if calls.Load() != 0 {
		t.Fatalf("the stale PG dispatch called schedule.run %d times after the row was deleted", calls.Load())
	}
	rows, err := d.ExtensionSchedules(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Extension == key.Extension && row.Contribution == key.Contribution {
			t.Fatalf("the deleted PG row was resurrected by the stale dispatch: %+v", row)
		}
	}
}
