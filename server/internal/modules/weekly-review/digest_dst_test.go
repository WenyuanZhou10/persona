package weeklyreview

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

type spanPort struct {
	*fakePort
	wordSpans [][2]time.Time
}

func (p *spanPort) OwnerWords(ctx context.Context, from, to time.Time, limit int) ([]modapi.WeeklyReviewWords, error) {
	p.wordSpans = append(p.wordSpans, [2]time.Time{from, to})
	return p.fakePort.OwnerWords(ctx, from, to, limit)
}

// OwnerAgentWords is asked for the same spans as OwnerWords; wordSpans counts one source, so it records none.

func TestPrepareDigestsAcrossDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	onlyConversations := json.RawMessage(`{"enabled":false,"weekday":5,"time":"17:00","sources":{"todos":false,"assistant":false,"conversations":true,"agents":false,"chats":false,"knowledge":false}}`)

	t.Run("fall_back_midnight_window", func(t *testing.T) {
		// DST ends in America/New_York on Sunday 2026-11-01 (25-hour day).
		// A window ending at local midnight 2026-11-07 00:00 EST covers 7 calendar days: 2026-10-31..2026-11-06.
		now := time.Date(2026, 11, 7, 0, 0, 0, 0, ny)
		base := newFakePort(t)
		base.loc = ny
		base.setting = onlyConversations
		base.answers = map[string]string{"digest": "- summary", "narrative": digestNarrative}
		base.words = []modapi.WeeklyReviewWords{
			{At: time.Date(2026, 11, 1, 23, 30, 0, 0, ny), Conversation: "c", Text: "Sunday late"},
			{At: time.Date(2026, 11, 2, 9, 15, 0, 0, ny), Conversation: "c", Text: "Monday morning"},
			{At: time.Date(2026, 11, 6, 23, 30, 0, 0, ny), Conversation: "c", Text: "Friday late"},
		}
		port := &spanPort{fakePort: base}
		s := newService(port, t.Logf)
		s.now = func() time.Time { return now }

		ctx := context.Background()
		if _, err := s.begin(ctx, now); err != nil {
			t.Fatal(err)
		}
		s.prepareWaiting(ctx)

		if len(port.wordSpans) != 7 {
			t.Fatalf("queried %d day spans, want 7: %v", len(port.wordSpans), port.wordSpans)
		}
		for i, sp := range port.wordSpans {
			wantStart := time.Date(2026, 10, 31+i, 0, 0, 0, 0, ny)
			wantEnd := time.Date(2026, 10, 31+i+1, 0, 0, 0, 0, ny)
			if !sp[0].Equal(wantStart) || !sp[1].Equal(wantEnd) {
				t.Errorf("day %d span = [%s, %s), want [%s, %s)", i, sp[0].Format(time.RFC3339), sp[1].Format(time.RFC3339), wantStart.Format(time.RFC3339), wantEnd.Format(time.RFC3339))
			}
		}
		if _, extra := base.rows[digestKey+"2026-11-07"]; extra {
			t.Fatalf("unexpected cached digest for 2026-11-07 outside 7-day window")
		}

		asked := base.asked("digest")
		if len(asked) != 3 {
			t.Fatalf("asked %d digests, want 3", len(asked))
		}
		wantDays := []struct {
			date string
			at   string
			text string
		}{
			{"2026-11-01", "23:30", "Sunday late"},
			{"2026-11-02", "09:15", "Monday morning"},
			{"2026-11-06", "23:30", "Friday late"},
		}
		for i, want := range wantDays {
			var ev evidence
			if err := json.Unmarshal([]byte(asked[i].user), &ev); err != nil {
				t.Fatalf("unmarshal digest %d: %v", i, err)
			}
			if ev.Date != want.date || len(ev.Words) != 1 || ev.Words[0].At != want.at || ev.Words[0].Text != want.text {
				t.Errorf("digest %d = %+v, want date=%s word=(%s %q)", i, ev, want.date, want.at, want.text)
			}
		}
	})

	t.Run("spring_forward", func(t *testing.T) {
		// DST starts in America/New_York on Sunday 2026-03-08 (23-hour day).
		now := time.Date(2026, 3, 13, 17, 0, 0, 0, ny)
		base := newFakePort(t)
		base.loc = ny
		base.setting = onlyConversations
		base.answers = map[string]string{"digest": "- summary", "narrative": digestNarrative}
		base.words = []modapi.WeeklyReviewWords{
			{At: time.Date(2026, 3, 9, 0, 30, 0, 0, ny), Conversation: "c", Text: "Monday early"},
			{At: time.Date(2026, 3, 9, 9, 15, 0, 0, ny), Conversation: "c", Text: "Monday morning"},
		}
		port := &spanPort{fakePort: base}
		s := newService(port, t.Logf)
		s.now = func() time.Time { return now }

		ctx := context.Background()
		if _, err := s.begin(ctx, now); err != nil {
			t.Fatal(err)
		}
		s.prepareWaiting(ctx)

		if len(port.wordSpans) != 7 {
			t.Fatalf("queried %d day spans, want 7", len(port.wordSpans))
		}
		// Sunday 2026-03-08 must span exactly 23 hours: 00:00 EST -> 00:00 EDT next day.
		sunStart := time.Date(2026, 3, 8, 0, 0, 0, 0, ny)
		monStart := time.Date(2026, 3, 9, 0, 0, 0, 0, ny)
		if !port.wordSpans[1][0].Equal(sunStart) || !port.wordSpans[1][1].Equal(monStart) {
			t.Errorf("Sunday span = [%s, %s), want [%s, %s)",
				port.wordSpans[1][0].Format(time.RFC3339), port.wordSpans[1][1].Format(time.RFC3339),
				sunStart.Format(time.RFC3339), monStart.Format(time.RFC3339))
		}

		asked := base.asked("digest")
		if len(asked) != 1 {
			t.Fatalf("asked %d digests, want 1 (only Monday 2026-03-09)", len(asked))
		}
		var ev evidence
		if err := json.Unmarshal([]byte(asked[0].user), &ev); err != nil {
			t.Fatalf("unmarshal digest: %v", err)
		}
		if ev.Date != "2026-03-09" || len(ev.Words) != 2 ||
			ev.Words[0].At != "00:30" || ev.Words[0].Text != "Monday early" ||
			ev.Words[1].At != "09:15" || ev.Words[1].Text != "Monday morning" {
			t.Errorf("Monday digest = %+v, want date=2026-03-09 words=[(00:30 Monday early), (09:15 Monday morning)]", ev)
		}
	})
}
