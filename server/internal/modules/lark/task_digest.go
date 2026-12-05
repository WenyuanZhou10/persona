package lark

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The digest window timing shared by the agent completion digest (#19008, agent_digest.go) and the
// Feishu-PR1 scheduled-task digest. A window stays open digestWindow from its first arrival; a card
// may be silently edited for digestRenotify before a fresh summary card is reposted (Feishu edits
// do not notify); a debounced trailing flush posts the closing summary after a burst settles.
const (
	digestWindow   = 30 * time.Minute
	digestRenotify = 10 * time.Minute
	// digestMost is how many recent entries a digest card shows; the total still counts every entry.
	digestMost = 8
)

// digestDriver is the rendering, transport and host side of one kind of digest window. The
// keyedCoalescer owns the window state machine and its locking/generation rules; each kind supplies
// how an entry becomes a card and how cards are posted, edited and bound to a reply target.
type digestDriver[E any] interface {
	digestNow() time.Time
	digestLater(delay time.Duration, f func())
	digestLog(format string, args ...any)
	// renderFirst renders the card for a window's first arrival (the ordinary single-result card).
	renderFirst(ctx context.Context, key string, e E) (*botcard.Card, string)
	// renderSummary renders the coalesced summary from the retained latest entries and the total.
	renderSummary(ctx context.Context, key string, entries []E, total int) (*botcard.Card, string)
	digestPost(ctx context.Context, card *botcard.Card, fallback string) (messageID string, err error)
	digestUpdate(ctx context.Context, messageID string, card *botcard.Card) error
	// rememberFirst/rememberSummary bind a posted card so a reply to it routes to the right conversation.
	rememberFirst(ctx context.Context, messageID, key string, e E)
	rememberSummary(ctx context.Context, messageID, key string)
	// flushContext builds the context for a trailing flush (the host base context, the send-as kind
	// and the push timeout).
	flushContext(key string) (context.Context, context.CancelFunc)
	// flushAllowed re-checks the bot switches before the trailing flush posts.
	flushAllowed(ctx context.Context) bool
}

// keyedCoalescer keeps one digest window per key: the agent stream uses one fixed key (its historical
// single window), while task digests key by machine+session so each scheduled-task conversation has
// its own editable card. Each window has its own locks, so a slow post in one key never serializes
// another key. The state machine is the #19008 one extracted verbatim from the agent digest.
type keyedCoalescer[E any] struct {
	window   time.Duration
	renotify time.Duration
	most     int
	driver   digestDriver[E]

	mu      sync.Mutex
	windows map[string]*digestWindowState[E]
}

// digestWindowState is one key's coalescing state. mu guards the fields; postMu serializes the
// network operations and is always acquired before mu (never the reverse).
type digestWindowState[E any] struct {
	mu           sync.Mutex
	postMu       sync.Mutex
	key          string
	opened       time.Time
	cardPostedAt time.Time
	total        int
	messageID    string
	entries      []E
	dirty        bool   // holds arrivals not yet announced by a fresh post
	flushGen     uint64 // monotonic token invalidating superseded PostLater flush callbacks
}

func newKeyedCoalescer[E any](window, renotify time.Duration, most int, driver digestDriver[E]) *keyedCoalescer[E] {
	return &keyedCoalescer[E]{
		window: window, renotify: renotify, most: most, driver: driver,
		windows: map[string]*digestWindowState[E]{},
	}
}

// windowFor returns the key's window, creating it once.
func (c *keyedCoalescer[E]) windowFor(key string) *digestWindowState[E] {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.windows[key]
	if w == nil {
		w = &digestWindowState[E]{key: key}
		c.windows[key] = w
	}
	return w
}

// windowTotal reports one key's accumulated arrival count (tests and the concurrent-safety check).
func (c *keyedCoalescer[E]) windowTotal(key string) int {
	w := c.windowFor(key)
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.total
}

// Add records one result in key's window and runs the delivery decision: the first arrival posts the
// ordinary single-result card; later arrivals edit the active card while it is within renotify, and
// post a fresh summary once renotify has elapsed (or no card is tracked). An update error falls back
// to a fresh summary unless it is rate limiting (the trailing flush is armed instead) or the card is
// gone (the tracked message is forgotten first).
func (c *keyedCoalescer[E]) Add(ctx context.Context, key string, e E) {
	w := c.windowFor(key)
	w.postMu.Lock() // network posts and edits run serialized so arrivals stay ordered per window
	defer w.postMu.Unlock()
	now := c.driver.digestNow()
	w.mu.Lock()
	if w.opened.IsZero() || now.Sub(w.opened) >= c.window {
		w.opened, w.cardPostedAt, w.total, w.messageID, w.entries, w.dirty = now, time.Time{}, 0, "", nil, false
		w.flushGen++
	}
	w.total++
	w.dirty = true
	if len(w.entries) < c.most {
		w.entries = append(w.entries, e)
	} else {
		copy(w.entries, w.entries[1:])
		w.entries[len(w.entries)-1] = e
	}
	windowOpened := w.opened
	first, messageID, cardPostedAt := w.total == 1, w.messageID, w.cardPostedAt
	entries, total := cloneDigestEntries(w.entries), w.total
	w.mu.Unlock()

	// First in the window: the ordinary single-result card, so one result still reads as before.
	if first {
		card, fallback := c.driver.renderFirst(ctx, key, e)
		mid, err := c.driver.digestPost(ctx, card, fallback)
		if err != nil {
			c.driver.digestLog("first card: %v", err)
			return
		}
		w.mu.Lock()
		updated := w.opened.Equal(windowOpened) && w.messageID == ""
		if updated {
			w.messageID = mid
			w.cardPostedAt = now
			w.dirty = false
			w.flushGen++
		}
		w.mu.Unlock()
		c.driver.rememberFirst(ctx, mid, key, e)
		if updated {
			c.armFlush(w, windowOpened, mid)
		}
		return
	}
	card, fallback := c.driver.renderSummary(ctx, key, entries, total)
	if messageID == "" || cardPostedAt.IsZero() || now.Sub(cardPostedAt) >= c.renotify {
		// No card recorded yet, or the current card has only been silently edited for at least
		// renotify (edits do not notify): post a fresh summary card.
		c.postSummary(ctx, w, key, windowOpened, messageID, now, card, fallback, true)
		return
	}
	if err := c.driver.digestUpdate(ctx, messageID, card); err != nil {
		c.driver.digestLog("update: %v", err)
		if botcard.RateLimited(err) {
			// Do not post a replacement under rate limiting; keep the messageID and rely on the
			// trailing flush (or a later arrival) once the burst settles.
			c.armFlush(w, windowOpened, messageID)
			return
		}
		replaceID := messageID
		if botcard.MessageGone(err) {
			// The card was withdrawn or deleted: forget it before reposting so a fallback failure
			// does not keep retrying updates against a gone message.
			w.mu.Lock()
			if w.opened.Equal(windowOpened) && w.messageID == messageID {
				w.messageID = ""
				w.cardPostedAt = time.Time{}
				w.flushGen++
			}
			w.mu.Unlock()
			replaceID = ""
		}
		// Fall back to posting a fresh summary so the result is not silently lost.
		c.postSummary(ctx, w, key, windowOpened, replaceID, now, card, fallback, true)
		return
	}
	c.driver.rememberSummary(ctx, messageID, key)
	c.armFlush(w, windowOpened, messageID)
}

// postSummary posts a new summary card and tracks it on the window. When arm is true it also arms
// the trailing flush for the new card. Caller must hold w.postMu.
func (c *keyedCoalescer[E]) postSummary(ctx context.Context, w *digestWindowState[E], key string, windowOpened time.Time, replaceID string, now time.Time, card *botcard.Card, fallback string, arm bool) {
	mid, err := c.driver.digestPost(ctx, card, fallback)
	if err != nil {
		c.driver.digestLog("summary post: %v", err)
		return
	}
	w.mu.Lock()
	updated := w.opened.Equal(windowOpened) && (w.messageID == replaceID || w.messageID == "")
	if updated {
		w.messageID = mid
		w.cardPostedAt = now
		w.dirty = false
		w.flushGen++
	}
	w.mu.Unlock()
	c.driver.rememberSummary(ctx, mid, key)
	if updated && arm {
		c.armFlush(w, windowOpened, mid)
	}
}

// armFlush schedules a debounced trailing summary for messageID. Host.PostLater has no cancel handle,
// so each arm increments flushGen and superseded callbacks exit as no-ops. Caller must hold w.postMu.
func (c *keyedCoalescer[E]) armFlush(w *digestWindowState[E], windowOpened time.Time, messageID string) {
	if messageID == "" {
		return
	}
	w.mu.Lock()
	if !w.opened.Equal(windowOpened) || w.messageID != messageID {
		w.mu.Unlock()
		return
	}
	w.flushGen++
	gen := w.flushGen
	w.mu.Unlock()
	c.driver.digestLater(c.renotify, func() {
		c.flush(w.key, windowOpened, messageID, gen)
	})
}

// flush posts a closing summary when a burst stopped after silent edits on messageID. It does not
// re-arm a timer, avoiding periodic reposts while idle.
func (c *keyedCoalescer[E]) flush(key string, windowOpened time.Time, messageID string, gen uint64) {
	w := c.windowFor(key)
	ctx, cancel := c.driver.flushContext(key)
	defer cancel()
	if ctx.Err() != nil {
		return
	}
	w.postMu.Lock()
	defer w.postMu.Unlock()
	w.mu.Lock()
	if w.flushGen != gen || !w.opened.Equal(windowOpened) || w.messageID != messageID || !w.dirty || len(w.entries) == 0 {
		w.mu.Unlock()
		return
	}
	entries, total := cloneDigestEntries(w.entries), w.total
	w.mu.Unlock()
	if !c.driver.flushAllowed(ctx) {
		return
	}
	card, fallback := c.driver.renderSummary(ctx, key, entries, total)
	c.postSummary(ctx, w, key, windowOpened, messageID, c.driver.digestNow(), card, fallback, false)
}

func cloneDigestEntries[E any](in []E) []E {
	return append([]E(nil), in...)
}

// ---- scheduled-task digest (Feishu-PR1) ----

// taskDigestKeySep separates machine and session in a task window key; IDs never contain NUL.
const taskDigestKeySep = "\x00"

// taskDigestKey is the per-conversation window identity: one digest card stream per scheduled-task
// conversation in the owner DM. Thread-delivered task mirrors bypass the coalescer and keep their
// topic path.
func taskDigestKey(to assistantwire.SessionRef) string {
	return to.MachineID + taskDigestKeySep + to.SessionID
}

// taskDigestEntry is one routine task result retained in a task window.
type taskDigestEntry struct {
	to    assistantwire.SessionRef
	label string // the localized task/source label (card subtitle and thread title context)
	head  string // one-line row title (the turn's short question, else the label)
	text  string // the answer body, clipped at render
}

// TaskDigestMirror coalesces one routine scheduled-task result turn into the per-conversation digest
// window. Core has already applied feishutier.Classify and the feishu.task_digest.enabled kill
// switch; decisions, asks, P0/error/failure turns and the kill-switch-off path call Mirror instead.
// Language is resolved from the host context as the agent digest does.
func (l *Layer) TaskDigestMirror(ctx context.Context, to assistantwire.LarkMirror, turn assistantwire.LarkMirrorTurn) {
	s := l.chat()
	ctx, cancel := context.WithTimeout(s.sendAs(ctx, "task", to.MachineID, to.SessionID), pushTimeout)
	defer cancel()
	f, ready := s.feishuFeatures(ctx)
	if !ready || !f.Pushes {
		return
	}
	head := strings.TrimSpace(turn.Question)
	if head == "" {
		head = strings.TrimSpace(oneLine(to.Label))
	}
	entry := taskDigestEntry{
		to:    to.SessionRef,
		label: strings.TrimSpace(oneLine(to.Label)),
		head:  clip(head, 80),
		text:  turn.Answer,
	}
	l.tasks.Add(ctx, taskDigestKey(to.SessionRef), entry)
}

// taskDigestDriver adapts the task window to the shared coalescer's driver interface.
type taskDigestDriver struct{ l *Layer }

func (d taskDigestDriver) core() core { return d.l.chat() }

func (d taskDigestDriver) digestNow() time.Time { return d.core().h.PostNow() }

func (d taskDigestDriver) digestLater(delay time.Duration, f func()) {
	d.core().h.PostLater(delay, f)
}

func (d taskDigestDriver) digestLog(format string, args ...any) {
	d.core().h.Logf("bots: task digest: "+format, args...)
}

func (d taskDigestDriver) renderFirst(ctx context.Context, _ string, e taskDigestEntry) (*botcard.Card, string) {
	return taskDigestCard(d.core().botLang(ctx), d.core(), ctx, []taskDigestEntry{e}, 1)
}

func (d taskDigestDriver) renderSummary(ctx context.Context, _ string, entries []taskDigestEntry, total int) (*botcard.Card, string) {
	return taskDigestCard(d.core().botLang(ctx), d.core(), ctx, entries, total)
}

func (d taskDigestDriver) digestPost(ctx context.Context, card *botcard.Card, fallback string) (string, error) {
	return d.core().botPost(ctx, "", card, fallback)
}

func (d taskDigestDriver) digestUpdate(ctx context.Context, messageID string, card *botcard.Card) error {
	return d.core().botUpdateCard(ctx, messageID, card)
}

func (d taskDigestDriver) rememberFirst(ctx context.Context, messageID, key string, _ taskDigestEntry) {
	d.remember(ctx, messageID, key)
}

func (d taskDigestDriver) rememberSummary(ctx context.Context, messageID, key string) {
	d.remember(ctx, messageID, key)
}

// remember binds the digest card to its task conversation: a reply to the edited/renotify card
// continues that scheduled task's session, as a reply to the per-run mirror did.
func (d taskDigestDriver) remember(ctx context.Context, messageID, key string) {
	machine, session, _ := strings.Cut(key, taskDigestKeySep)
	s := d.core()
	s.rememberBotThread(messageID, botTarget{Kind: targetPersona, MachineID: machine, SessionID: session},
		i18n.T(s.botLang(ctx), "assistant-feishu_cards.task_digest_title"))
}

func (d taskDigestDriver) flushContext(key string) (context.Context, context.CancelFunc) {
	machine, session, _ := strings.Cut(key, taskDigestKeySep)
	s := d.core()
	base := s.h.RunCtx()
	if base == nil {
		base = context.Background()
	}
	return context.WithTimeout(s.sendAs(base, "task", machine, session), pushTimeout)
}

func (d taskDigestDriver) flushAllowed(ctx context.Context) bool {
	f, ready := d.core().feishuFeatures(ctx)
	return ready && f.Pushes
}

// taskDigestCard renders a per-conversation task digest and its plain-text fallback: the shared
// latest-8 rows with total count, one-line title, task label, a clipped summary and a PageBtn deep
// link per recent row. The richer taskResultCard template (status marks, machine·time, folded full
// answer and inline decision buttons) is Feishu-PR3/PR4; this card delivers the PR1 coalescing.
func taskDigestCard(l i18n.Lang, s core, ctx context.Context, entries []taskDigestEntry, total int) (*botcard.Card, string) {
	title := i18n.T(l, "assistant-feishu_cards.task_digest_title")
	head := title + " · " + strconv.Itoa(total)
	subtitle := i18n.T(l, "assistant-feishu_cards.task_digest_note", i18n.Args{"count": total})
	if len(entries) > 0 && entries[0].label != "" {
		subtitle = entries[0].label + " · " + subtitle
	}
	card := botcard.NewCard(head, botcard.Blue, head).Subtitle(subtitle)
	var fb strings.Builder
	fb.WriteString(head + "\n")
	for i, e := range entries {
		if i > 0 {
			card.HR()
		}
		rowHead := clip(oneLine(e.head), 80)
		line := "**" + botcard.EscapeMarkdown(rowHead) + "**"
		if e.label != "" {
			line += " · " + botcard.EscapeMarkdown(clip(oneLine(e.label), 40))
		}
		card.Markdown(line)
		text := clip(sanitizeAgentDoneBody(oneLine(e.text)), 240)
		if text != "" {
			card.Markdown(botcard.CardMarkdown(text))
		}
		fb.WriteString("· " + rowHead + "\n")
		if text != "" {
			fb.WriteString(text + "\n")
		}
		if i < 4 {
			if u := digestButtonURL(s.openButton(ctx, e.to.MachineID, e.to.SessionID)); u != "" {
				card.AppendToLinks(botcard.PageBtn(clip(rowHead, 18), u))
			}
		}
	}
	if total > len(entries) {
		more := i18n.T(l, "assistant-feishu_cards.task_digest_more", i18n.Args{"more": total - len(entries)})
		card.Note(more)
		fb.WriteString(more + "\n")
	}
	return card, strings.TrimSpace(fb.String())
}
