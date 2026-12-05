package hub

import (
	"container/heap"
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Structured owner-ask pushes ring once per reason or state while waiting on the owner:
// "todo:<id>:<reason>" (assistantwire.TodoPushKey) and "concern:<id>:<state>". Legacy keys
// ("todo:<id>@<round>") and unstructured keys are unaffected. Repeat pushes with the same
// structured key within gradingDedupWindow (12h) are held regardless of push level (including P0).
// For concerns, moving to another state releases the earlier state; EventFleetResolved releases
// the to-do, concern, or tracked card.

// todoPushBook tracks when each structured todo/concern push key last rang and linked card IDs.
type todoPushBook struct {
	mu    sync.Mutex
	at    map[string]time.Time
	cards map[string]string
}

func (p *Pusher) todoPushNow() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func structuredPushKeyParts(key string) (kind, id, token string, ok bool) {
	if id, reason, matched := assistantwire.TodoPushKeyParts(key); matched {
		return "todo", id, reason, true
	}
	rest, found := strings.CutPrefix(strings.TrimSpace(key), "concern:")
	if !found || strings.Contains(rest, "@") {
		return "", "", "", false
	}
	id, state, found := strings.Cut(rest, ":")
	id, state = strings.TrimSpace(id), strings.TrimSpace(state)
	if !found || id == "" || state == "" {
		return "", "", "", false
	}
	return "concern", id, state, true
}

func concernOfResolvedCard(cardID string) string {
	cardID = strings.TrimSpace(cardID)
	if rest, ok := strings.CutPrefix(cardID, "concern-ask:"); ok {
		return strings.TrimSpace(rest)
	}
	if rest, ok := strings.CutPrefix(cardID, "concern:"); ok {
		id, _, _ := strings.Cut(rest, ":")
		return strings.TrimSpace(id)
	}
	return ""
}

func deletePrefixedLocked(b *todoPushBook, skip string, prefixes ...string) {
	has := func(s string) bool {
		for _, p := range prefixes {
			if strings.HasPrefix(s, p) {
				return true
			}
		}
		return false
	}
	for k := range b.at {
		if k != skip && has(k) {
			delete(b.at, k)
		}
	}
	for cid, mapped := range b.cards {
		if mapped != skip && has(mapped) {
			delete(b.cards, cid)
		}
	}
}

func (p *Pusher) claimTodoPush(key string) bool {
	return p.claimTodoPushCard(key, "")
}

func (p *Pusher) claimTodoPushCard(key, cardID string) bool {
	if p == nil {
		return true
	}
	kind, id, token, ok := structuredPushKeyParts(key)
	if !ok {
		return true
	}
	canonical := kind + ":" + id + ":" + token
	now := p.todoPushNow()
	b := &p.todoPushes
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, at := range b.at {
		if now.Sub(at) >= gradingDedupWindow {
			delete(b.at, k)
		}
	}
	for cid, mapped := range b.cards {
		if _, alive := b.at[mapped]; !alive {
			delete(b.cards, cid)
		}
	}
	if at, seen := b.at[canonical]; seen && now.Sub(at) < gradingDedupWindow {
		return false
	}
	if kind == "concern" {
		deletePrefixedLocked(b, canonical, "concern:"+id+":")
	}
	if b.at == nil {
		b.at = map[string]time.Time{}
	}
	b.at[canonical] = now
	if cid := strings.TrimSpace(cardID); cid != "" {
		if b.cards == nil {
			b.cards = map[string]string{}
		}
		b.cards[cid] = canonical
	}
	return true
}

func (p *Pusher) todoPushOver(id string) {
	id = strings.TrimSpace(id)
	if p == nil || id == "" {
		return
	}
	b := &p.todoPushes
	b.mu.Lock()
	defer b.mu.Unlock()
	deletePrefixedLocked(b, "", "todo:"+id+":", "concern:"+id+":")
}

func (p *Pusher) resolvedPushOver(cardID string) {
	if p == nil {
		return
	}
	if todo := assistantwire.TodoOfAskCard(cardID); todo != "" {
		p.todoPushOver(todo)
		return
	}
	if concern := concernOfResolvedCard(cardID); concern != "" {
		p.todoPushOver(concern)
		return
	}
	cid := strings.TrimSpace(cardID)
	if cid == "" {
		return
	}
	b := &p.todoPushes
	b.mu.Lock()
	defer b.mu.Unlock()
	key, ok := b.cards[cid]
	if !ok {
		return
	}
	delete(b.cards, cid)
	if kind, id, _, valid := structuredPushKeyParts(key); valid {
		deletePrefixedLocked(b, "", kind+":"+id+":")
		return
	}
	delete(b.at, key)
}

// notifyKeylessCooldown is how long a keyless notify_user alert keeps the same content about one
// session quiet after it was handed to a device route. It is separate from the twelve-hour
// structured-key rule: this is a model-driven notice, not a to-do still waiting on the owner.
const notifyKeylessCooldown = 10 * time.Minute

// maxNotifyCooldownEntries bounds live reservations and delivered cooldowns together. The oldest
// reservation is evicted at the cap, so high-cardinality input cannot grow this book without limit.
const maxNotifyCooldownEntries = 4096

// notifyCooldownKey is comparable without encoding identities into a delimiter-separated string.
// content is the full SHA-256 of two uint64-length-prefixed byte strings, so embedded NUL bytes,
// slashes and every other byte keep their original title/body boundary.
type notifyCooldownKey struct {
	manager, machineID, sessionID string
	content                       [32]byte
}

// notifyCooldownReservation names one atomic claim. token distinguishes it from a later claim of
// the same key after expiry, release or eviction; a stale attempt must never release that new claim.
type notifyCooldownReservation struct {
	key   notifyCooldownKey
	token uint64
}

type notifyCooldownEntry struct {
	key   notifyCooldownKey
	token uint64
	at    time.Time
	index int
}

// notifyCooldownQueue orders live entries by reservation time, then token for deterministic ties.
// It makes expiry sweeps and oldest-entry eviction O(log N), rather than scanning the whole map on
// every new notification.
type notifyCooldownQueue []*notifyCooldownEntry

func (q notifyCooldownQueue) Len() int { return len(q) }
func (q notifyCooldownQueue) Less(i, j int) bool {
	if q[i].at.Equal(q[j].at) {
		return q[i].token < q[j].token
	}
	return q[i].at.Before(q[j].at)
}
func (q notifyCooldownQueue) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].index, q[j].index = i, j
}
func (q *notifyCooldownQueue) Push(v any) {
	e := v.(*notifyCooldownEntry)
	e.index = len(*q)
	*q = append(*q, e)
}
func (q *notifyCooldownQueue) Pop() any {
	old := *q
	last := len(old) - 1
	e := old[last]
	old[last] = nil
	e.index = -1
	*q = old[:last]
	return e
}

// notifyCooldownBook remembers keyless notify_user reservations. A reservation suppresses
// concurrent duplicates before push grading; it becomes the ten-minute cooldown only when the push
// was handed to at least one device route. Failed, held and zero-device attempts release it.
type notifyCooldownBook struct {
	mu        sync.Mutex
	at        map[notifyCooldownKey]*notifyCooldownEntry
	queue     notifyCooldownQueue
	nextToken uint64
}

// keylessNotifyKey derives the dedup identity from the manager, machine, session and exact content.
// Identity fields stay structured. Only title and body need hashing; their fixed-width length
// prefixes make the encoded byte sequence unambiguous even when either contains NUL.
func keylessNotifyKey(manager, machineID, sessionID, title, body string) notifyCooldownKey {
	hash := sha256.New()
	var size [8]byte
	for _, s := range []string{title, body} {
		binary.BigEndian.PutUint64(size[:], uint64(len(s)))
		hash.Write(size[:])
		hash.Write([]byte(s))
	}
	var content [32]byte
	copy(content[:], hash.Sum(nil))
	return notifyCooldownKey{manager: manager, machineID: machineID, sessionID: sessionID, content: content}
}

// reserveKeylessNotify atomically reserves key before grading. Only one concurrent caller can
// reserve a live key. Expired entries are removed from the heap root, and a full book evicts its
// oldest entry, keeping both memory and per-claim work bounded.
func (p *Pusher) reserveKeylessNotify(key notifyCooldownKey) (notifyCooldownReservation, bool) {
	if p == nil {
		return notifyCooldownReservation{}, true
	}
	now := p.todoPushNow()
	b := &p.notifyCooldowns
	b.mu.Lock()
	defer b.mu.Unlock()
	if current := b.at[key]; current != nil {
		if now.Sub(current.at) < notifyKeylessCooldown {
			return notifyCooldownReservation{}, false
		}
		b.removeLocked(current)
	}
	for len(b.queue) > 0 && now.Sub(b.queue[0].at) >= notifyKeylessCooldown {
		b.removeLocked(b.queue[0])
	}
	if len(b.at) >= maxNotifyCooldownEntries {
		b.removeLocked(b.queue[0])
	}
	b.nextToken++
	if b.nextToken == 0 { // keep zero reserved for the nil-pusher reservation
		b.nextToken++
	}
	if b.at == nil {
		b.at = map[notifyCooldownKey]*notifyCooldownEntry{}
	}
	e := &notifyCooldownEntry{key: key, token: b.nextToken, at: now}
	heap.Push(&b.queue, e)
	b.at[key] = e
	return notifyCooldownReservation{key: key, token: e.token}, true
}

// settleKeylessNotify releases reservation unless delivered reports the existing pushOutcome
// success contract: no error, no grading hold and at least one selected device route. Success
// leaves the original reservation in place as the cooldown record.
func (p *Pusher) settleKeylessNotify(reservation notifyCooldownReservation, delivered bool) {
	if delivered {
		return
	}
	p.releaseKeylessNotify(reservation)
}

// releaseKeylessNotify removes exactly reservation's claim. If expiry or capacity eviction already
// allowed a newer claim of the same key, its different token makes this release a no-op.
func (p *Pusher) releaseKeylessNotify(reservation notifyCooldownReservation) {
	if p == nil || reservation.token == 0 {
		return
	}
	b := &p.notifyCooldowns
	b.mu.Lock()
	defer b.mu.Unlock()
	if current := b.at[reservation.key]; current != nil && current.token == reservation.token {
		b.removeLocked(current)
	}
}

// removeLocked removes a live entry from both indexes. b.mu is held.
func (b *notifyCooldownBook) removeLocked(e *notifyCooldownEntry) {
	if b.at[e.key] != e {
		return
	}
	delete(b.at, e.key)
	heap.Remove(&b.queue, e.index)
}
