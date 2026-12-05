package assistant

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

// larkRequestAccount sets a Feishu item's OLAccount for the lark.account the hub runs with now.
func (b *inboxBook) larkRequestAccount(it *InboxItem) {
	if it.Lark == nil {
		return
	}
	it.Lark.OLAccount = 0
	if a := larkItemAccount(it); a != max(b.larkAccount, 1) {
		it.Lark.OLAccount = a
	}
}

// larkItemAccount is the gateway account a Feishu item came from; zero in rows from before accounts were recorded
// is account 1.
func larkItemAccount(it *InboxItem) int {
	if it.Lark == nil {
		return 0
	}
	return max(it.Lark.AccountID, 1)
}

// InboxCollected is inbox.collected: what one collection of the hub read. It applies what changed; the items a
// plugin's connector starts enter the list once triaged (admitInbox, in the background): until then nothing lists,
// stores or works on them. A round older than the last one applied of the hub's run is dropped (it was held up on the
// way); while what the inbox keeps can't be read the round is refused (errInboxUnavailable: the hub hands it again).
func (s *Service) InboxCollected(ctx context.Context, r assistantwire.InboxRound) error {
	if err := s.inboxReady(ctx); err != nil {
		return err
	}
	b := &s.inbox
	b.running.Lock()
	defer b.running.Unlock()
	if r.Seq > 0 {
		if r.Epoch == b.epoch && r.Seq <= b.seq {
			s.logf("inbox: round %d is older than %d, which was applied: dropped", r.Seq, b.seq)
			return nil
		}
		b.epoch, b.seq = r.Epoch, r.Seq
	}
	cfg := s.inboxConfig(ctx)
	b.knowExtensions(cfg.Extensions)
	b.srcMu.Lock()
	for id, name := range r.Names {
		b.names[id] = name
	}
	for _, src := range r.Sources {
		b.names[src.ID] = src.Name
		b.builtin[src.ID] = !src.Extension
		if src.Extension {
			b.extensions[src.ID] = true
		}
		for kind, d := range src.Kinds {
			b.kinds[src.ID+"/"+kind] = d
		}
		if src.Via != "" {
			b.vias[src.ID] = inboxVia{connector: src.Via, source: src.ViaSource, chats: src.Chats}
		}
	}
	b.srcMu.Unlock()
	captureExternal := s.externalInboxDB() != nil
	b.mu.Lock()
	b.externalCapture = captureExternal
	b.larkAccount = cfg.LarkAccount
	b.batch = newInboxBatch()
	if r.Replay {
		b.batch.only = map[string]bool{}
	} else {
		for _, src := range r.Sources {
			if src.Off || src.ReadError != "" {
				continue
			}
			if src.Group {
				if !b.settleGrouped[src.ID] {
					if b.settleGrouped == nil {
						b.settleGrouped = map[string]bool{}
					}
					b.settleGrouped[src.ID] = true
					delete(b.settleNoGroup, src.ID)
				}
			} else {
				delete(b.settleGrouped, src.ID)
				if b.settleNoGroup == nil {
					b.settleNoGroup = map[string]bool{}
				}
				b.settleNoGroup[src.ID] = true
			}
		}
	}
	b.mu.Unlock()
	var changed []*InboxItem
	// Mail (the hub's own), then the connectors in the order the hub has them.
	if r.Mail != nil {
		changed = append(changed, s.collectMail(ctx, r.Mail)...)
	}
	for _, src := range r.Sources {
		if src.ReadError != "" && len(src.Things) == 0 {
			continue // not read, and nothing held for it: what it had stays, and so does its held-back count
		}
		// A failed source may still carry what an earlier round read while the manager was away (the hub's held round,
		// mergeRounds): those things are applied; the failure is noted below either way.
		changed = append(changed, s.collectSource(ctx, src)...)
	}
	b.mu.Lock()
	readsChanged := false
	if !r.Replay {
		readsChanged = b.recordReads(r)
	}
	batch := b.batch
	batch.registered = r.Names
	if r.Replay {
		for _, src := range r.Sources {
			for _, thing := range src.Things {
				for _, it := range b.items {
					if it.open() && it.Source == src.ID && it.Connector != nil && it.Connector.Thread == thing.Thread && it.Last == thing.Last {
						batch.only[it.ID] = true
					}
				}
			}
		}
	}
	// Done past inboxForget leaves memory; its row stays as history until purgeInboxHistory (below) deletes it.
	for id, it := range b.items {
		if !r.Replay && it.DoneAt != nil && time.Since(*it.DoneAt) > inboxForget {
			b.drop(id)
		}
	}
	now := time.Now()
	// The round's last step files and tiers what it changed: those writes are taken up again (roundWrite), and the
	// mutes' filings join them. A row that fails is undone to what it holds, and the sources bring it again (#91).
	for _, it := range changed {
		b.roundWrite(it)
	}
	changed = append(changed, b.roundMuted(b.applyMutes(now, batch.only))...)
	if !r.Replay {
		// Normal merge maintenance may change rows outside an explicit recovery's selection.
		changed = b.followMerged(append(changed, b.releaseMembers()...), now)
	}
	b.mu.Unlock()
	s.prepareExternalInbox(ctx, changed)
	b.mu.Lock()
	changed, todo := b.sortBatch(batch, changed, now)
	b.applyRuledPolicies(changed)
	b.settleRound()
	ws := b.roundSaved(changed)
	var replayIDs []string
	var replayMoves []inboxMove
	for id := range batch.only {
		if it := b.items[id]; it != nil && it.open() { // the mute pass may have filed a selected item
			replayIDs = append(replayIDs, id)
			replayMoves = append(replayMoves, inboxMove{id, it.Last})
		}
	}
	b.batch = nil
	b.mu.Unlock()
	failed := s.saveInboxUndo(ctx, changed, s.undoWrites(ws, "what the round changed"))
	if r.Replay && len(failed) > 0 {
		return fmt.Errorf("Inbox replay could not save %d item(s); inspect retained items before retrying", len(failed))
	}
	if r.Replay {
		if len(replayIDs) > 0 {
			s.handoffLarkMentions(ctx, replayIDs...)
			s.handleRecoveredInbox(ctx, replayMoves)
		}
		// Recovery must not wake or maintain any unrelated Inbox item.
		return nil
	}
	s.ageOutInboxNoise(ctx, time.Now())
	s.handoffLarkMentions(ctx)
	if st := s.inboxDB(); st != nil {
		s.purgeInboxHistory(ctx, st, now)
	}
	if readsChanged && len(changed) == 0 {
		s.inboxChanged(ctx, nil) // nothing came in, but which sources could be read did (saveInbox tells otherwise)
	}
	if s.inboxTodoForwardOn(ctx) {
		s.forwardInboxSoon(ctx)
	}
	s.triageInbox(ctx)
	s.settleInbox(ctx) // "Needs you" events the owner answered in the source, or that were closed there (inbox_settle.go)
	s.translateInbox(ctx)
	s.admitInbox(ctx, batch, todo)
	return nil
}

// inboxMove identifies one activity even if ordinary polling advances its row.
type inboxMove struct{ id, last string }

// An explicit recovery may name an older request than the twin's normal age
// limit. Queue only the selected activities, retaining their actual source time
// and the user's existing twin enablement, policy and concurrency limits.
func (s *Service) handleRecoveredInbox(ctx context.Context, moves []inboxMove) {
	if len(moves) == 0 {
		return
	}
	go func() {
		ctx := context.WithoutCancel(ctx)
		b := &s.inbox
		// Built-in recoveries are already admitted, but unruled messages still
		// need normal triage before escalation. Do not run the global pass.
		b.triaging.Lock()
		var ready []inboxMove
		for _, move := range moves {
			b.mu.Lock()
			it := b.items[move.id]
			needsTriage := it != nil && it.Last == move.last && it.open() && !it.handled() &&
				it.TriagedAt != it.Last && it.Context != ""
			b.mu.Unlock()
			if needsTriage {
				if w := s.triage(ctx, it, move.last); w != nil {
					s.saveWrites(ctx, []*inboxWrite{w}, "its recovered triage")
				}
			}
			b.mu.Lock()
			it = b.items[move.id]
			// Legacy queued records also need a saved model or rule tier before the start pass can take them.
			if it != nil && it.Last == move.last && it.open() && (it.handled() || it.tiered()) {
				ready = append(ready, move)
			}
			b.mu.Unlock()
		}
		b.triaging.Unlock()
		if len(ready) == 0 {
			return // An empty selection would make the helpers below operate globally.
		}
		inboxCfg := s.inboxConfig(ctx)
		cfg := inboxCfg.Agent
		if !cfg.Enabled {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, inboxAgentStartWait)
		defer cancel()
		policy := compileReplyPolicy(inboxCfg.ReplyPolicy)
		s.gateReplyPolicyQueue(ctx, policy, time.Time{}, ready...)
		s.saveWrites(ctx, b.escalateWithPolicy(time.Time{}, time.Now(), policy, ready...), "the recovered items' escalation")
		if !b.handing.TryLock() {
			return // an ordinary pass, or the next round, can start the selected queued work
		}
		s.startInboxAgents(ctx, cfg, ready...)
		b.handing.Unlock()
		if b.handAgain.Load() {
			s.handInbox(ctx) // a normal event arrived while the recovery held the start lock
		}
	}()
}

// recordReads keeps which of a round's sources could not be read, under b.mu: a source read now (or off) is cleared,
// one that failed is marked, one the hub no longer has goes, the others keep theirs. The mail accounts are a mail
// round's (those it names as failed; a round without mail keeps them, and they go with mail itself). It says whether
// that changed.
func (b *inboxBook) recordReads(r assistantwire.InboxRound) bool {
	next := map[string]string{}
	for id, code := range b.readErrs {
		if _, there := r.Names[id]; r.Names == nil || there {
			next[id] = code
		}
	}
	for _, src := range r.Sources {
		if src.ReadError != "" {
			next[src.ID] = src.ReadError
		} else {
			delete(next, src.ID)
		}
	}
	if r.MailReadError != "" {
		next["mail"] = string(r.MailReadError)
	} else if r.Round == assistantwire.RoundFull {
		delete(next, "mail")
	}
	changed := len(next) != len(b.readErrs)
	for id, code := range next {
		changed = changed || b.readErrs[id] != code
	}
	b.readErrs = next
	mailChanged := b.recordMailReads(r)
	return changed || mailChanged
}

// ---- the connectors' ----

// withoutCounts are a source's generic things with no extra.count, for one that does not say what it means there
// (InboxSource.Counts): each of their moves counts one, as it always did.
func withoutCounts(things []connector.InboxThing) []connector.InboxThing {
	var out []connector.InboxThing
	for i, t := range things {
		if t.Extra == nil || t.Extra.Count == 0 {
			continue
		}
		if out == nil {
			out = slices.Clone(things)
		}
		x := *t.Extra
		x.Count = 0
		out[i].Extra = &x
	}
	if out == nil {
		return things
	}
	return out
}

// collectSource applies one connector's things: its batches go to be related to events (in the background), a
// migrated connector's things with extra keep the items' own blocks, the others become generic items; then the open
// items its rules now leave out are filed.
func (s *Service) collectSource(ctx context.Context, src assistantwire.InboxSource) []*InboxItem {
	b := &s.inbox
	b.readSource(src.ID, src.Name)
	if len(src.Things) == 0 && !src.Settles {
		return nil
	}
	// The conversations that wrote into a batch's chat as the user hear of it (chat_reply.go); the batch goes on as it is.
	s.tellChatWriters(ctx, src)
	// Follow-ups waiting for a reply in one of these chats look at it now (schedule_wake_on.go); the things go on as they are.
	s.noteWakeOnThings(src)
	// State reports update their existing events; batches of new messages go to the model, not the list.
	things, changed := s.applyGroupStates(ctx, src, s.prepareOwnerPromises(ctx, src))
	things = s.relateBatches(ctx, src, things)
	var own []connector.InboxThing // a migrated connector's things that keep the inbox's own item shape
	if src.Migrated {
		generic := things[:0:0]
		for _, t := range things {
			if t.Extra.HasBlock() { // only rule_tier (GitHub's, #2830): a generic item like any connector's
				own = append(own, t)
			} else {
				generic = append(generic, t)
			}
		}
		things = generic
	}
	if !src.Counts {
		things = withoutCounts(things)
	}
	b.mu.Lock()
	changed = append(changed, b.applyConnector(src.ID, src.Name, things, time.Now())...)
	changed = append(changed, b.applyMigrated(src.ID, own, time.Now())...)
	b.settleRound()
	b.mu.Unlock()
	if src.Settles {
		changed = append(changed, s.settleConnector(ctx, src.ID)...)
	}
	return changed
}
