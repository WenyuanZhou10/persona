package progress

import (
	"context"
	"time"
)

// Running says the progress's loop runs: for tests, which must not ask for a run to find out.
func Running(p *Progress) bool { return p.running.Load() }

// Quiet makes the run under way look quiet for d and lets the loop's check end it, as its ticker would.
func Quiet(p *Progress, d time.Duration) {
	p.mu.Lock()
	r := p.run
	p.mu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	r.last = time.Now().Add(-d)
	r.mu.Unlock()
	p.lapse(context.Background())
}
