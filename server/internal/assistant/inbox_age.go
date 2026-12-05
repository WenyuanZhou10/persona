package assistant

import (
	"context"
	"time"
)

const doneByAgedOut = "aged_out"

func (it *InboxItem) noiseCanAgeOut(cutoff time.Time) bool {
	if it.UpdatedAt.IsZero() || !it.UpdatedAt.Before(cutoff) || it.status() != StatusNoise || it.nowKey() != NowFolded {
		return false
	}
	// A folded row can still belong to someone's work.
	return !(it.Folder != "" && it.FolderBy != FolderByModel) &&
		len(it.Handoffs) == 0 && it.Follow == nil && !it.handled() &&
		it.TodoForward == nil && (it.Parent == nil || it.Parent.Kind != ParentTodo) &&
		(it.Agent == nil || it.Agent.TodoID == "" && it.Agent.DeferredAt == nil)
}

func (s *Service) ageOutInboxNoise(ctx context.Context, now time.Time) {
	b := &s.inbox
	cutoff := now.Add(-inboxWindow)
	var candidates []string
	b.mu.Lock()
	for id, it := range b.items {
		if it.noiseCanAgeOut(cutoff) {
			candidates = append(candidates, id)
		}
	}
	b.mu.Unlock()
	if len(candidates) == 0 {
		return
	}
	// To-do backlinks and task links may live outside the Inbox row.
	linked := map[string]bool{}
	if read := s.inboxTodoLinkReader(); read != nil {
		links, err := read(ctx, candidates)
		if err != nil {
			s.logf("inbox: read task links before aging out noise: %v", err)
			return
		}
		for _, link := range links {
			linked[link.InboxItem] = true
		}
	}
	var writes []*inboxFiling
	b.mu.Lock()
	for _, id := range candidates {
		it := b.items[id]
		if linked[id] || it == nil || !it.noiseCanAgeOut(cutoff) || b.filing[id] != nil {
			continue
		}
		w := b.beginFiling(it, now, doneByAgedOut)
		b.file(it, now, w.why)
		w.close = true
		b.settleFiling(w)
		writes = append(writes, w)
	}
	b.mu.Unlock()
	s.saveInboxFilings(ctx, writes)
}
