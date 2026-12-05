package larksync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/larksyncwire"
)

// Pending linked-document queue constants and retry schedule.
const (
	// pendingLinksMost caps the per-binding persisted queue in lark_sync_cursors.
	pendingLinksMost = 5000

	// recentLinkWindow: during an initial chat/search backfill (no prior cursor), messages within the last 24 hours
	// still receive live (non-backfill) priority so fresh links are never stuck behind older historical messages.
	recentLinkWindow = 24 * time.Hour

	linkStatusPending      = ""
	linkStatusForbidden    = "forbidden"
	linkStatusScopeMissing = "scope_missing"
	linkStatusFailed       = "failed"

	transientLinkRetryWait = 15 * time.Minute
)

// linkRetryBackoff is the wait between automatic retries of forbidden (403) or scope_missing links when the binding's
// authorization has not visibly changed yet. Links are never permanently abandoned; the wait caps at 24 hours.
var linkRetryBackoff = []time.Duration{
	time.Hour,
	6 * time.Hour,
	24 * time.Hour,
}

// pendingLink is one cloud document or wiki link persisted in lark_sync_cursors[larksyncwire.PendingLinksCursor].
type pendingLink struct {
	Token         string   `json:"token"`
	ObjType       string   `json:"obj_type"`
	URL           string   `json:"url,omitempty"`
	Alias         string   `json:"alias,omitempty"`
	Title         string   `json:"title,omitempty"`
	Entries       []string `json:"entries,omitempty"`
	Signals       []string `json:"signals,omitempty"`
	Edited        int64    `json:"edited,omitempty"`
	MessageAt     int64    `json:"message_at,omitempty"`
	Backfill      bool     `json:"backfill,omitempty"`
	Status        string   `json:"status,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	LastAttemptAt int64    `json:"last_attempt_at,omitempty"`
	RetryAfter    int64    `json:"retry_after,omitempty"`
	Attempts      int      `json:"attempts,omitempty"`
}

// canonicalPendingEntries normalizes discovery entries into a deduplicated slice ordered from strongest to weakest
// signal rank (with lexical tie-break) so entries[0] is always the strongest originating entry.
func canonicalPendingEntries(entries []string) []string {
	var out []string
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" || slices.Contains(out, e) {
			continue
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b string) int {
		if ra, rb := entrySignalRank(a), entrySignalRank(b); ra != rb {
			return rb - ra
		}
		return strings.Compare(a, b)
	})
	return out
}

// pendingLinkEntries returns the canonical discovery entries for a queued link, defaulting to EntryMessage for
// message and external KB links (including legacy cursors persisted without Entries). A cursor entry carrying explicit
// non-mentions signals without Entries falls back to EntryDocSearch so it never synthesizes mentions.
func pendingLinkEntries(it *pendingLink) []string {
	if it != nil {
		if entries := canonicalPendingEntries(it.Entries); len(entries) > 0 {
			return entries
		}
		if sigs := kbwire.CanonicalSignals(it.Signals); len(sigs) > 0 && !slices.Contains(sigs, kbwire.SignalMentions) {
			return []string{larksyncwire.EntryDocSearch}
		}
	}
	return []string{larksyncwire.EntryMessage}
}

// compactPendingEntries canonicalizes entries for persistence, omitting the default message_link-only value.
func compactPendingEntries(entries []string) []string {
	norm := canonicalPendingEntries(entries)
	if len(norm) == 1 && norm[0] == larksyncwire.EntryMessage {
		return nil
	}
	return norm
}

// pendingLinkSignals returns the canonical document signals for a queued link, defaulting to mentions for message
// and external KB links (including legacy cursors persisted without Signals).
func pendingLinkSignals(it *pendingLink) []string {
	if it != nil {
		if sigs := kbwire.CanonicalSignals(it.Signals); len(sigs) > 0 {
			return sigs
		}
	}
	return []string{kbwire.SignalMentions}
}

// compactPendingSignals canonicalizes signals for persistence, omitting the default mentions-only value.
func compactPendingSignals(signals []string) []string {
	sigs := kbwire.CanonicalSignals(signals)
	if len(sigs) == 1 && sigs[0] == kbwire.SignalMentions {
		return nil
	}
	return sigs
}

// pendingLinksState is the JSON envelope stored under larksyncwire.PendingLinksCursor.
type pendingLinksState struct {
	AuthEpoch string        `json:"auth_epoch,omitempty"`
	Items     []pendingLink `json:"items,omitempty"`
}

// ExtractDocLinks extracts Feishu / Lark cloud document and wiki links (excluding minutes, handled by readMinutes)
// from a synced message text (larksyncwire.PendingLinkBackfiller).
func (*Syncer) ExtractDocLinks(text string) []larksyncwire.PendingLinkCandidate {
	if !strings.Contains(text, "http") {
		return nil
	}
	var out []larksyncwire.PendingLinkCandidate
	for _, raw := range linkPattern.FindAllString(text, -1) {
		u := trimLinkURL(raw)
		objType, tok, ok := docLinkFromURL(u)
		if !ok || objType == "minutes" || tok == "" {
			continue
		}
		out = append(out, larksyncwire.PendingLinkCandidate{
			Token:   tok,
			ObjType: larksyncwire.LinkObjType(objType),
			URL:     u,
		})
	}
	return out
}

// MergePendingLinks merges historical remediation candidates into an existing PendingLinksCursor payload as Backfill
// entries without duplicating tokens (or resolved wiki aliases) or downgrading existing live entries.
func (*Syncer) MergePendingLinks(existingCursor string, add []larksyncwire.PendingLinkCandidate) (string, int) {
	if len(add) == 0 {
		return existingCursor, 0
	}
	st := parsePendingLinksState(existingCursor)
	byToken := map[string]*pendingLink{}
	byAlias := map[string]string{}
	for i := range st.Items {
		it := st.Items[i]
		if it.Token == "" || it.ObjType == "" {
			continue
		}
		cp := it
		byToken[cp.Token] = &cp
		if cp.Alias != "" {
			byAlias[cp.Alias] = cp.Token
		}
	}
	added := 0
	for _, c := range add {
		objType := string(c.ObjType)
		if c.Token == "" || objType == "" || objType == "minutes" {
			continue
		}
		if _, ok := byToken[c.Token]; ok {
			continue
		}
		if _, ok := byAlias[c.Token]; ok {
			continue
		}
		msgAt := int64(0)
		if !c.MessageAt.IsZero() {
			msgAt = c.MessageAt.Unix()
		}
		cp := pendingLink{
			Token:     c.Token,
			ObjType:   objType,
			URL:       c.URL,
			MessageAt: msgAt,
			Backfill:  true,
		}
		byToken[cp.Token] = &cp
		added++
	}
	if added == 0 {
		return existingCursor, 0
	}
	items := collectAndTrimPendingLinks(byToken)
	raw, err := marshalPendingLinksState(st.AuthEpoch, items)
	if err != nil {
		return existingCursor, 0
	}
	return raw, added
}

// mergeExternalKBLinks merges link-only Feishu / Lark document, wiki, and minutes stubs recorded in the knowledge base
// by other connectors into an existing PendingLinksCursor payload. Existing queued tokens (and resolved wiki aliases)
// keep their status and retry schedule; links seen within recentLinkWindow receive live priority.
func mergeExternalKBLinks(existingCursor string, kbItems []kbwire.Item, haveBody map[string]bool, aliasHasBody map[string]bool, now time.Time) (string, int) {
	if len(kbItems) == 0 {
		return existingCursor, 0
	}
	st := parsePendingLinksState(existingCursor)
	byToken := map[string]*pendingLink{}
	byAlias := map[string]string{}
	for i := range st.Items {
		it := st.Items[i]
		if it.Token == "" || it.ObjType == "" {
			continue
		}
		cp := it
		byToken[cp.Token] = &cp
		if cp.Alias != "" {
			byAlias[cp.Alias] = cp.Token
		}
	}
	type extCand struct {
		token     string
		objType   string
		url       string
		messageAt time.Time
	}
	cands := map[string]extCand{}
	var order []string
	for _, it := range kbItems {
		u := strings.TrimSpace(it.URL)
		if u == "" {
			continue
		}
		objType, tok, ok := docLinkFromURL(u)
		if !ok || tok == "" {
			continue
		}
		if prev, seen := cands[tok]; seen {
			if it.At.After(prev.messageAt) {
				prev.messageAt = it.At
			}
			if prev.url == "" || (strings.Contains(prev.url, "/wiki/") && !strings.Contains(u, "/wiki/")) {
				prev.url = u
			}
			cands[tok] = prev
			continue
		}
		cands[tok] = extCand{token: tok, objType: objType, url: u, messageAt: it.At}
		order = append(order, tok)
	}
	added := 0
	for _, tok := range order {
		c := cands[tok]
		key := larksyncwire.KeyDoc + c.token
		if c.objType == "minutes" {
			key = larksyncwire.KeyMinute + c.token
		}
		if haveBody[key] || aliasHasBody[c.token] {
			continue
		}
		if _, ok := byToken[c.token]; ok {
			continue
		}
		if _, ok := byAlias[c.token]; ok {
			continue
		}
		msgAt := int64(0)
		backfill := true
		if !c.messageAt.IsZero() {
			msgAt = c.messageAt.Unix()
			if !now.IsZero() && now.Sub(c.messageAt) <= recentLinkWindow {
				backfill = false
			}
		}
		cp := pendingLink{
			Token:     c.token,
			ObjType:   c.objType,
			URL:       c.url,
			MessageAt: msgAt,
			Backfill:  backfill,
		}
		byToken[cp.Token] = &cp
		added++
	}
	if added == 0 {
		return existingCursor, 0
	}
	items := collectAndTrimPendingLinks(byToken)
	raw, err := marshalPendingLinksState(st.AuthEpoch, items)
	if err != nil {
		return existingCursor, 0
	}
	return raw, added
}

func parsePendingLinksState(raw string) pendingLinksState {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return pendingLinksState{}
	}
	var st pendingLinksState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return pendingLinksState{}
	}
	return st
}

func marshalPendingLinksState(epoch string, items []pendingLink) (string, error) {
	if len(items) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(pendingLinksState{AuthEpoch: epoch, Items: items})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// authEpoch fingerprints the binding's current user authorization (AuthorizedAt + sorted unique GrantedScopes).
// When the owner re-authorizes or gains new scopes, the epoch changes and blocked links wake up immediately.
func authEpoch(b larksyncwire.Binding) string {
	if b.AuthorizedAt.IsZero() && len(b.GrantedScopes) == 0 {
		return ""
	}
	scopes := append([]string(nil), b.GrantedScopes...)
	sort.Strings(scopes)
	uniq := scopes[:0]
	for _, s := range scopes {
		if s != "" && (len(uniq) == 0 || uniq[len(uniq)-1] != s) {
			uniq = append(uniq, s)
		}
	}
	var sb strings.Builder
	if !b.AuthorizedAt.IsZero() {
		sb.WriteString(strconv.FormatInt(b.AuthorizedAt.UTC().Unix(), 10))
	}
	sb.WriteByte('|')
	sb.WriteString(strings.Join(uniq, ","))
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:8])
}

func retryBackoffFor(attempts int) time.Duration {
	if attempts <= 1 {
		return linkRetryBackoff[0]
	}
	idx := min(attempts-1, len(linkRetryBackoff)-1)
	return linkRetryBackoff[idx]
}

// loadPendingLinks loads the binding's persisted pending linked-doc queue from cursors once per run, waking
// scope_missing and forbidden entries immediately whenever the binding's authorization epoch changed.
func (r *run) loadPendingLinks() {
	if r.pendingLinksLoaded {
		return
	}
	r.pendingLinksLoaded = true
	r.pendingLinks = map[string]*pendingLink{}
	curEpoch := authEpoch(r.b)
	r.pendingLinksAuth = curEpoch

	st := parsePendingLinksState(r.cursors[larksyncwire.PendingLinksCursor])
	recovered := curEpoch != "" && st.AuthEpoch != curEpoch
	if curEpoch != "" && st.AuthEpoch != curEpoch && len(st.Items) > 0 {
		r.pendingLinksDirty = true
	}
	for _, it := range st.Items {
		if it.Token == "" || it.ObjType == "" {
			continue
		}
		if recovered {
			switch it.Status {
			case linkStatusScopeMissing:
				it.Status = linkStatusPending
				it.RetryAfter = 0
				it.Attempts = 0
				r.pendingLinksDirty = true
			case linkStatusForbidden:
				it.RetryAfter = 0
				r.pendingLinksDirty = true
			}
		}
		r.upsertPendingLink(it, false)
	}
}

// enqueueDocLeads merges all valid docLeads discovered in this run's messages into r.pendingLinks once per run.
func (r *run) enqueueDocLeads() {
	r.loadPendingLinks()
	if r.docLeadsEnqueued {
		return
	}
	r.docLeadsEnqueued = true
	for _, l := range r.docLeads {
		if l.token == "" || l.objType == "" || !r.valid(l.resource) {
			continue
		}
		r.upsertPendingLink(pendingLink{
			Token:     l.token,
			ObjType:   l.objType,
			URL:       l.url,
			MessageAt: l.messageAt,
			Backfill:  l.backfill,
		}, true)
	}
}

// upsertPendingLink inserts or merges item into r.pendingLinks, deduplicating by Token (obj_token) and resolved wiki
// Alias. Live references promote backfill items and clear retry delays when referenced again in a newer message.
// It reports whether r.pendingLinks was inserted into or updated.
func (r *run) upsertPendingLink(item pendingLink, fromLiveRun bool) bool {
	if item.Token == "" || item.ObjType == "" {
		return false
	}
	cur := r.pendingLinks[item.Token]
	if cur == nil {
		for _, existing := range r.pendingLinks {
			if existing.Alias != "" && existing.Alias == item.Token {
				cur = existing
				break
			}
		}
	}
	if cur == nil {
		cp := item
		r.pendingLinks[cp.Token] = &cp
		if fromLiveRun {
			r.pendingLinksDirty = true
		}
		return true
	}
	changed := false
	if item.MessageAt > cur.MessageAt {
		cur.MessageAt = item.MessageAt
		changed = true
	}
	if !item.Backfill && cur.Backfill {
		cur.Backfill = false
		changed = true
	}
	if item.Alias != "" && cur.Alias == "" {
		cur.Alias = item.Alias
		changed = true
	}
	if item.Title != "" && cur.Title == "" {
		cur.Title = item.Title
		changed = true
	}
	if item.Edited > cur.Edited {
		cur.Edited = item.Edited
		changed = true
	}
	if item.URL != "" && (cur.URL == "" || (strings.Contains(cur.URL, "/wiki/") && !strings.Contains(item.URL, "/wiki/"))) {
		cur.URL = item.URL
		changed = true
	}
	if merged := compactPendingEntries(append(pendingLinkEntries(cur), pendingLinkEntries(&item)...)); !slices.Equal(cur.Entries, merged) {
		cur.Entries = merged
		changed = true
	}
	if merged := compactPendingSignals(append(pendingLinkSignals(cur), pendingLinkSignals(&item)...)); !slices.Equal(cur.Signals, merged) {
		cur.Signals = merged
		changed = true
	}
	if fromLiveRun && cur.Status != linkStatusPending && (item.MessageAt == 0 || item.MessageAt > cur.LastAttemptAt) {
		if cur.RetryAfter != 0 {
			cur.RetryAfter = 0
			changed = true
		}
	}
	if changed && fromLiveRun {
		r.pendingLinksDirty = true
	}
	return changed
}

// resolvePendingWiki migrates a queued wiki node_token entry to its resolved obj_token, deduplicating against any
// existing obj_token entry in r.pendingLinks.
func (r *run) resolvePendingWiki(nodeToken string, node wikiNodeInfo) *pendingLink {
	old := r.pendingLinks[nodeToken]
	if old == nil {
		return nil
	}
	delete(r.pendingLinks, nodeToken)
	r.pendingLinksDirty = true

	merged := pendingLink{
		Token:     node.objToken,
		ObjType:   node.objType,
		URL:       old.URL,
		Alias:     nodeToken,
		Title:     cmpString(old.Title, node.title),
		Entries:   compactPendingEntries(pendingLinkEntries(old)),
		Signals:   compactPendingSignals(pendingLinkSignals(old)),
		Edited:    max(old.Edited, node.edited),
		MessageAt: old.MessageAt,
		Backfill:  old.Backfill,
		Status:    old.Status,
		Reason:    old.Reason,
		Attempts:  old.Attempts,
	}
	if existing := r.pendingLinks[node.objToken]; existing != nil {
		if merged.MessageAt > existing.MessageAt {
			existing.MessageAt = merged.MessageAt
		}
		if !merged.Backfill {
			existing.Backfill = false
		}
		if existing.Alias == "" {
			existing.Alias = nodeToken
		}
		if existing.Title == "" {
			existing.Title = merged.Title
		}
		if merged.Edited > existing.Edited {
			existing.Edited = merged.Edited
		}
		if existing.URL == "" {
			existing.URL = merged.URL
		}
		if entries := compactPendingEntries(append(pendingLinkEntries(existing), pendingLinkEntries(&merged)...)); !slices.Equal(existing.Entries, entries) {
			existing.Entries = entries
		}
		if sigs := compactPendingSignals(append(pendingLinkSignals(existing), pendingLinkSignals(&merged)...)); !slices.Equal(existing.Signals, sigs) {
			existing.Signals = sigs
		}
		if merged.Status == linkStatusPending && existing.Status != linkStatusPending {
			existing.RetryAfter = 0
		}
		return existing
	}
	r.pendingLinks[node.objToken] = &merged
	return &merged
}

func (r *run) markPendingFailure(token, status, reason string, wait time.Duration) {
	it := r.pendingLinks[token]
	if it == nil {
		return
	}
	now := r.s.now()
	it.Status = status
	it.Reason = reason
	it.LastAttemptAt = now.Unix()
	it.Attempts++
	if wait <= 0 {
		wait = retryBackoffFor(it.Attempts)
	}
	it.RetryAfter = now.Add(wait).Unix()
	r.pendingLinksDirty = true
}

func (r *run) removePendingLink(token string) {
	if _, ok := r.pendingLinks[token]; ok {
		delete(r.pendingLinks, token)
		r.pendingLinksDirty = true
	}
}

// deferForScope queues a listed document whose kind a missing scope refused as a scope_missing link: it is read
// again once the authorization changes (loadPendingLinks) and reported as a scope gap until then (reportScopeGaps).
// A document already waiting for a scope keeps its retry schedule, while preserving its originating entry and signals.
func (r *run) deferForScope(entry string, c docCandidate, err error) {
	r.loadPendingLinks()
	if r.upsertPendingLink(pendingLink{Token: c.objToken, ObjType: c.objType, URL: c.url, Alias: c.alias, Title: c.title,
		Entries: compactPendingEntries([]string{entry}), Signals: compactPendingSignals(c.signals), Edited: c.edited, Backfill: true}, false) {
		r.pendingLinksDirty = true
	}
	if it := r.pendingLinks[c.objToken]; it != nil && it.Status != linkStatusScopeMissing {
		r.markPendingFailure(c.objToken, linkStatusScopeMissing, unreadableReason(err), 0)
	}
}

// reportScopeGaps reports the documents still waiting in the queue for a missing scope (noteScopeGap), so the
// binding keeps naming the scope until a read of them succeeds.
func (r *run) reportScopeGaps() {
	for _, tok := range sortedKeys(r.pendingLinks) {
		if it := r.pendingLinks[tok]; it.Status == linkStatusScopeMissing {
			r.noteScopeGap(it.ObjType, it.Reason)
		}
	}
}

// wakeScopeType clears RetryAfter on any remaining queued scope_missing links of objType once a read of that type
// succeeds (proving the missing scope was restored).
func (r *run) wakeScopeType(objType string) {
	for _, it := range r.pendingLinks {
		if it.Status == linkStatusScopeMissing && it.ObjType == objType && it.RetryAfter != 0 {
			it.Status = linkStatusPending
			it.RetryAfter = 0
			it.Attempts = 0
			r.pendingLinksDirty = true
		}
	}
}

// comparePendingLinkPriority orders links for fetching:
// 1. Live / recent links (!Backfill) before historical backfill / remediation links (Backfill).
// 2. Fresh never-attempted links (Attempts == 0) before retries (Attempts > 0).
// 3. Newer message timestamps (MessageAt DESC) before older ones.
// 4. Deterministic token tie-breaker.
func comparePendingLinkPriority(a, b pendingLink) bool {
	if a.Backfill != b.Backfill {
		return !a.Backfill
	}
	aFresh := a.Attempts == 0 && a.Status == linkStatusPending
	bFresh := b.Attempts == 0 && b.Status == linkStatusPending
	if aFresh != bFresh {
		return aFresh
	}
	if a.MessageAt != b.MessageAt {
		return a.MessageAt > b.MessageAt
	}
	return a.Token < b.Token
}

func collectAndTrimPendingLinks(byToken map[string]*pendingLink) []pendingLink {
	items := make([]pendingLink, 0, len(byToken))
	for _, it := range byToken {
		items = append(items, *it)
	}
	sort.Slice(items, func(i, j int) bool {
		return comparePendingLinkPriority(items[i], items[j])
	})
	if len(items) > pendingLinksMost {
		items = items[:pendingLinksMost]
	}
	return items
}

// savePendingLinks merges any unfetched valid leads (even if readLinkedDocs was skipped due to budget exhaustion),
// prunes links already fetched with content in this run, and stages the updated queue cursor when changed.
func (r *run) savePendingLinks() {
	r.enqueueDocLeads()
	for tok, it := range r.pendingLinks {
		if it.ObjType == "minutes" {
			if st := r.docs[larksyncwire.KeyMinute+tok]; st != nil && st.fetched && st.lastErr == nil && (st.doc.Body != "" || st.doc.Revision > 0) {
				st.sightings = append(st.sightings, sighting{
					resource: larksyncwire.PendingLinksCursor,
					ref:      r.ref(larksyncwire.EntryMessage),
					revision: st.doc.Revision,
				})
				delete(r.pendingLinks, tok)
				r.pendingLinksDirty = true
			}
			continue
		}
		docTok := tok
		if it.ObjType == "wiki" {
			if node, ok := r.wikiNodes[tok]; ok && node.objToken != "" {
				docTok = node.objToken
			}
		}
		if st := r.docs[larksyncwire.KeyDoc+docTok]; st != nil && st.fetched && st.lastErr == nil && (st.doc.Body != "" || st.doc.Revision > 0) {
			sigs := pendingLinkSignals(it)
			for _, entry := range pendingLinkEntries(it) {
				st.sightings = append(st.sightings, sighting{
					resource: larksyncwire.PendingLinksCursor,
					ref:      r.ref(entry),
					revision: st.doc.Revision,
					signals:  sigs,
				})
			}
			delete(r.pendingLinks, tok)
			r.pendingLinksDirty = true
		}
	}
	prev := strings.TrimSpace(r.cursors[larksyncwire.PendingLinksCursor])
	if len(r.pendingLinks) == 0 && (prev == "" || prev == "{}") {
		return
	}
	if !r.pendingLinksDirty && prev != "" {
		return
	}
	items := collectAndTrimPendingLinks(r.pendingLinks)
	raw, err := marshalPendingLinksState(r.pendingLinksAuth, items)
	if err != nil {
		return
	}
	if raw != prev {
		r.moveCursor(larksyncwire.PendingLinksCursor, raw)
	}
}

func isPermissionCode(code int) bool {
	switch code {
	case 1770032, // docx forbidden / no permission
		131006,  // wiki permission denied
		1061004, // drive / file forbidden / export disabled / no permission
		1061005, // drive no permission
		1062007, // drive permission denied
		1254302, // bitable permission denied
		90202,   // sheets permission denied
		2091005: // minutes permission denied / export not allowed
		return true
	}
	return false
}

func isPermissionError(err error) bool {
	if err == nil || errors.Is(err, botcard.ErrTooLarge) {
		return false
	}
	e := asSyncError(err)
	if e == nil || e.Kind == larksyncwire.ErrKindScope {
		return false
	}
	if e.HTTPStatus == http.StatusForbidden || isPermissionCode(e.Code) {
		return true
	}
	msg := strings.ToLower(e.Msg)
	return strings.Contains(msg, "forbidden") ||
		strings.Contains(msg, "permission") ||
		strings.Contains(msg, "no access") ||
		strings.Contains(msg, "export disabled")
}

// readLinkedDocs drains the persistent per-binding pending linked-doc queue merged with links discovered in this run's
// messages, prioritizing newer live links ahead of historical backfill links. Unfinished links on budget exhaustion or
// rate limits remain in the queue for the next run (including ModeIM), and forbidden (403) / scope_missing links record
// their reason and stay queued for automatic retry after permission recovery.
func (r *run) readLinkedDocs(ctx context.Context) error {
	r.enqueueDocLeads()
	if len(r.pendingLinks) == 0 {
		return nil
	}

	nowSec := r.s.now().Unix()
	ready := make([]string, 0, len(r.pendingLinks))
	for tok, it := range r.pendingLinks {
		if it.RetryAfter > nowSec {
			continue
		}
		ready = append(ready, tok)
	}
	if len(ready) == 0 {
		return nil
	}
	sort.Slice(ready, func(i, j int) bool {
		return comparePendingLinkPriority(*r.pendingLinks[ready[i]], *r.pendingLinks[ready[j]])
	})
	capped := false
	if len(ready) > linkedDocsMost {
		ready = ready[:linkedDocsMost]
		capped = true
	}

	const linkRes = larksyncwire.PendingLinksCursor
	scopeBlocked := map[string]error{} // "wiki" | "meta" | objType -> scope error

	for start := 0; start < len(ready); start += metaBatchMost {
		if r.overBudget() {
			r.partial = true
			return nil
		}
		chunkTokens := ready[start:min(start+metaBatchMost, len(ready))]

		var direct []linkedCandidate
		directIdx := map[string]int{} // objToken -> index in direct
		addDirect := func(c linkedCandidate) {
			if c.objToken == "" {
				return
			}
			if i, ok := directIdx[c.objToken]; ok {
				if direct[i].alias == "" && c.alias != "" {
					direct[i].alias = c.alias
				}
				if direct[i].title == "" && c.title != "" {
					direct[i].title = c.title
				}
				if direct[i].edited == 0 && c.edited > 0 {
					direct[i].edited = c.edited
				}
				if direct[i].url == "" || (strings.Contains(direct[i].url, "/wiki/") && c.alias == "" && c.url != "") {
					direct[i].url = cmpString(c.url, direct[i].url)
				}
				direct[i].entries = canonicalPendingEntries(append(direct[i].entries, c.entries...))
				direct[i].signals = kbwire.CanonicalSignals(append(direct[i].signals, c.signals...))
				return
			}
			c.entries = canonicalPendingEntries(c.entries)
			c.signals = kbwire.CanonicalSignals(c.signals)
			directIdx[c.objToken] = len(direct)
			direct = append(direct, c)
		}

		// Step 1: resolve wiki links in this chunk to their underlying obj_token + obj_type.
		for _, tok := range chunkTokens {
			if r.overBudget() {
				r.partial = true
				return nil
			}
			it := r.pendingLinks[tok]
			if it == nil {
				continue // already resolved/deduplicated earlier in this run
			}
			if it.ObjType == "minutes" {
				if serr := scopeBlocked["minutes"]; serr != nil {
					r.markPendingFailure(it.Token, linkStatusScopeMissing, unreadableReason(serr), 0)
					continue
				}
				key := larksyncwire.KeyMinute + it.Token
				if err := r.lookup(ctx, key); err != nil {
					if fatal(err) {
						return err
					}
					r.fail("links:minutes:"+it.Token, err)
					r.markPendingFailure(it.Token, linkStatusFailed, unreadableReason(err), transientLinkRetryWait)
					continue
				}
				if err := r.readMinute(ctx, linkRes, key, minuteLead{token: it.Token, url: it.URL, resource: linkRes, entry: larksyncwire.EntryMessage}); err != nil {
					if fatal(err) {
						return err
					}
					if e := asSyncError(err); e != nil {
						switch e.Kind {
						case larksyncwire.ErrKindRateLimited:
							r.fail("links", err)
							return nil
						case larksyncwire.ErrKindScope:
							r.noteScopeGap("minutes", err.Error())
							scopeBlocked["minutes"] = err
							r.markPendingFailure(it.Token, linkStatusScopeMissing, unreadableReason(err), 0)
							continue
						}
					}
					r.fail("links:minutes:"+it.Token, err)
					r.markPendingFailure(it.Token, linkStatusFailed, unreadableReason(err), transientLinkRetryWait)
					continue
				}
				st := r.docs[key]
				if st != nil && isPermissionError(st.lastErr) {
					r.markPendingFailure(it.Token, linkStatusForbidden, cmpString(st.doc.Note, unreadableReason(st.lastErr)), 0)
					continue
				}
				if st != nil && st.fetched && st.doc.Body != "" {
					r.wakeScopeType("minutes")
				}
				r.removePendingLink(it.Token)
				continue
			}
			if it.ObjType != "wiki" {
				addDirect(linkedCandidate{
					docCandidate: docCandidate{
						objToken: it.Token,
						objType:  it.ObjType,
						title:    it.Title,
						url:      it.URL,
						alias:    it.Alias,
						edited:   it.Edited,
						signals:  pendingLinkSignals(it),
					},
					resource: linkRes,
					entries:  pendingLinkEntries(it),
				})
				continue
			}
			if serr := scopeBlocked["wiki"]; serr != nil {
				reason := unreadableReason(serr)
				r.recordUnreadableEntries(linkRes, pendingLinkEntries(it), it.Token, "wiki", it.Token, it.URL, reason, pendingLinkSignals(it)...)
				r.markPendingFailure(it.Token, linkStatusScopeMissing, reason, 0)
				continue
			}
			node, ok := r.wikiNodes[it.Token]
			if !ok {
				var data struct {
					Node struct {
						NodeToken   string `json:"node_token"`
						ObjToken    string `json:"obj_token"`
						ObjType     string `json:"obj_type"`
						Title       string `json:"title"`
						Owner       string `json:"owner"`
						Creator     string `json:"creator"`
						ObjEditTime string `json:"obj_edit_time"`
					} `json:"node"`
				}
				err := r.sess.getJSON(ctx, request{
					family: famWiki,
					op:     "get wiki node",
					path:   "/open-apis/wiki/v2/spaces/get_node",
					query:  map[string]string{"token": it.Token},
				}, &data)
				if err != nil {
					if fatal(err) {
						return err
					}
					if e := asSyncError(err); e != nil {
						switch e.Kind {
						case larksyncwire.ErrKindRateLimited:
							r.fail("links", err)
							return nil
						case larksyncwire.ErrKindScope:
							// A gap, not a failure: the link waits as scope_missing (reportScopeGaps).
							scopeBlocked["wiki"] = err
							reason := unreadableReason(err)
							r.recordUnreadableEntries(linkRes, pendingLinkEntries(it), it.Token, "wiki", it.Token, it.URL, reason, pendingLinkSignals(it)...)
							r.markPendingFailure(it.Token, linkStatusScopeMissing, reason, 0)
							continue
						case larksyncwire.ErrKindTransient:
							r.fail("links:wiki:"+it.Token, err)
							r.markPendingFailure(it.Token, linkStatusFailed, unreadableReason(err), transientLinkRetryWait)
							continue
						}
					}
					reason := unreadableReason(err)
					r.recordUnreadableEntries(linkRes, pendingLinkEntries(it), it.Token, "wiki", it.Token, it.URL, reason, pendingLinkSignals(it)...)
					if isPermissionError(err) {
						r.markPendingFailure(it.Token, linkStatusForbidden, reason, 0)
					} else {
						r.removePendingLink(it.Token)
					}
					continue
				}
				node = wikiNodeInfo{
					objToken: data.Node.ObjToken,
					objType:  strings.ToLower(data.Node.ObjType),
					title:    data.Node.Title,
					owner:    strings.TrimSpace(data.Node.Owner),
					creator:  strings.TrimSpace(data.Node.Creator),
					edited:   parseUnix(data.Node.ObjEditTime),
				}
				r.wikiNodes[it.Token] = node
				r.wakeScopeType("wiki")
			}
			if node.objType == "minutes" && node.objToken != "" {
				r.leads = append(r.leads, minuteLead{token: node.objToken, url: it.URL, resource: linkRes, entry: larksyncwire.EntryMessage})
				r.removePendingLink(it.Token)
				continue
			}
			if !docType(node.objType) || node.objToken == "" {
				r.removePendingLink(it.Token)
				continue
			}
			resolved := r.resolvePendingWiki(it.Token, node)
			if resolved == nil {
				continue
			}
			sigs := pendingLinkSignals(resolved)
			if node.personal || r.isOwner(node.owner) || r.isOwner(node.creator) {
				sigs = kbwire.CanonicalSignals(append(sigs, kbwire.SignalAuthored))
				if compacted := compactPendingSignals(sigs); !slices.Equal(resolved.Signals, compacted) {
					resolved.Signals = compacted
					r.pendingLinksDirty = true
				}
			}
			addDirect(linkedCandidate{
				docCandidate: docCandidate{
					objToken: resolved.Token,
					objType:  resolved.ObjType,
					title:    resolved.Title,
					url:      resolved.URL,
					alias:    resolved.Alias,
					edited:   resolved.Edited,
					signals:  sigs,
				},
				resource: linkRes,
				entries:  pendingLinkEntries(resolved),
			})
		}

		if len(direct) == 0 {
			continue
		}

		// Step 2: batch-query Drive metadata for direct candidates in this chunk that still need title / edit time.
		var needMeta []int
		for i, c := range direct {
			if st := r.docs[larksyncwire.KeyDoc+c.objToken]; st != nil && st.fetched {
				continue // already read in readDrive / readWiki this run
			}
			if c.title == "" || c.edited == 0 {
				needMeta = append(needMeta, i)
			}
		}
		if len(needMeta) > 0 && scopeBlocked["meta"] == nil {
			metas, failed, err := r.batchDocMeta(ctx, direct, needMeta)
			if err != nil {
				if fatal(err) {
					return err
				}
				if e := asSyncError(err); e != nil {
					switch e.Kind {
					case larksyncwire.ErrKindRateLimited:
						r.fail("links", err)
						return nil
					case larksyncwire.ErrKindScope:
						r.noteScopeGap("meta", err.Error())
						scopeBlocked["meta"] = err
					}
				}
			}
			for _, i := range needMeta {
				tok := direct[i].objToken
				if m, ok := metas[tok]; ok {
					if direct[i].title == "" {
						direct[i].title = m.title
					}
					if m.edited > direct[i].edited {
						direct[i].edited = m.edited
					}
					if m.url != "" && (direct[i].url == "" || strings.Contains(direct[i].url, "/wiki/")) {
						direct[i].url = m.url
					}
					if m.docType != "" && docType(m.docType) {
						direct[i].objType = m.docType
					}
					if r.isOwner(m.ownerID) {
						direct[i].signals = kbwire.CanonicalSignals(append(direct[i].signals, kbwire.SignalAuthored))
					}
					if pl := r.pendingLinks[tok]; pl != nil {
						if pl.Title == "" && direct[i].title != "" {
							pl.Title = direct[i].title
							r.pendingLinksDirty = true
						}
						if direct[i].edited > pl.Edited {
							pl.Edited = direct[i].edited
							r.pendingLinksDirty = true
						}
						if direct[i].url != "" && pl.URL != direct[i].url {
							pl.URL = direct[i].url
							r.pendingLinksDirty = true
						}
						if direct[i].objType != "" && pl.ObjType != direct[i].objType {
							pl.ObjType = direct[i].objType
							r.pendingLinksDirty = true
						}
						if compacted := compactPendingSignals(direct[i].signals); !slices.Equal(pl.Signals, compacted) {
							pl.Signals = compacted
							r.pendingLinksDirty = true
						}
					}
				} else if code, ok := failed[tok]; ok {
					direct[i].metaFailCode = code
				}
			}
		}

		// Step 3: read each resolved document via consider, isolating per-document failures and keeping retryable
		// permission / scope / transient errors in the persistent queue.
		for _, c := range direct {
			if r.overBudget() {
				r.partial = true
				return nil
			}
			if serr := scopeBlocked[c.objType]; serr != nil {
				reason := unreadableReason(serr)
				r.recordUnreadableEntries(c.resource, c.entries, c.objToken, c.objType, c.alias, c.url, reason, c.signals...)
				r.markPendingFailure(c.objToken, linkStatusScopeMissing, reason, 0)
				continue
			}
			if c.objType == "file" && c.title == "" {
				if serr := scopeBlocked["meta"]; serr != nil {
					reason := unreadableReason(serr)
					r.recordUnreadableEntries(c.resource, c.entries, c.objToken, c.objType, c.alias, c.url, reason, c.signals...)
					r.markPendingFailure(c.objToken, linkStatusScopeMissing, reason, 0)
					continue
				}
				if c.metaFailCode != 0 {
					reason := fmt.Sprintf("unreadable: drive metadata failed (code %d)", c.metaFailCode)
					r.recordUnreadableEntries(c.resource, c.entries, c.objToken, c.objType, c.alias, c.url, reason, c.signals...)
					if isPermissionCode(c.metaFailCode) {
						r.markPendingFailure(c.objToken, linkStatusForbidden, reason, 0)
					} else {
						r.removePendingLink(c.objToken)
					}
					continue
				}
			}
			primaryEntry := larksyncwire.EntryMessage
			if len(c.entries) > 0 {
				primaryEntry = c.entries[0]
			}
			if err := r.consider(ctx, c.resource, primaryEntry, c.docCandidate); err != nil {
				if fatal(err) {
					return err
				}
				if e := asSyncError(err); e != nil {
					switch e.Kind {
					case larksyncwire.ErrKindRateLimited:
						r.fail("links", err)
						return nil
					case larksyncwire.ErrKindScope:
						// A gap, not a failure: the link waits as scope_missing (reportScopeGaps).
						scopeBlocked[c.objType] = err
						reason := unreadableReason(err)
						r.recordUnreadableEntries(c.resource, c.entries, c.objToken, c.objType, c.alias, c.url, reason, c.signals...)
						r.markPendingFailure(c.objToken, linkStatusScopeMissing, reason, 0)
						continue
					}
				}
				r.fail("links:"+c.objToken, err)
				r.markPendingFailure(c.objToken, linkStatusFailed, unreadableReason(err), transientLinkRetryWait)
				continue
			}
			st := r.docs[larksyncwire.KeyDoc+c.objToken]
			if st != nil && len(c.entries) > 1 {
				rev := max(st.doc.Revision, 0)
				if n := len(st.sightings); n > 0 {
					rev = st.sightings[n-1].revision
				}
				sigs := kbwire.CanonicalSignals(c.signals)
				for _, entry := range c.entries[1:] {
					st.sightings = append(st.sightings, sighting{
						resource: c.resource,
						ref:      r.ref(entry),
						revision: rev,
						signals:  sigs,
					})
				}
			}
			if st != nil && isPermissionError(st.lastErr) {
				r.markPendingFailure(c.objToken, linkStatusForbidden, cmpString(st.doc.Note, unreadableReason(st.lastErr)), 0)
				continue
			}
			if st != nil && st.fetched && st.doc.Body != "" {
				r.wakeScopeType(c.objType)
			}
			r.removePendingLink(c.objToken)
		}
	}
	if capped {
		r.partial = true
	}
	return nil
}
