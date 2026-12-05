package node

// codexQueueEntry is one entry of a Codex app-server thread's persistent queue
// (`thread/queue/list`). Only the fields the Send-now reconciliation uses are decoded.
type codexQueueEntry struct {
	ID    string `json:"id"`
	Input []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"input"`
}

// text returns the entry's concatenated text input. Codex stores one text item for an
// owner follow-up; joining every text item keeps matching honest if that shape changes.
func (e codexQueueEntry) text() string {
	out := ""
	for _, in := range e.Input {
		if in.Type == "text" && in.Text != "" {
			if out != "" {
				out += "\n"
			}
			out += in.Text
		}
	}
	return out
}

// textOnly reports whether every decoded input item is text. A submission that also carries an
// image, skill mention or another typed item is not safe to steer as text and then delete whole.
func (e codexQueueEntry) textOnly() bool {
	if len(e.Input) == 0 {
		return false
	}
	for _, in := range e.Input {
		if in.Type != "text" {
			return false
		}
	}
	return true
}

// planCodexQueuedNow decides which persistent Codex queue entry a Send-now for `want`
// (the first message Persona shows as queued) must steer into the running turn.
//
// The app-server offers no atomic "send this queued item now": the node steers the same
// text (`turn/steer`, delivered at the next tool boundary without interrupting) and then
// deletes the persistent entry so Codex does not deliver it again at turn end. The match
// therefore has to be unique: with no entries the queue lives only in the TUI's memory
// (nothing safe to reconcile), and several same-text entries cannot be told apart.
func planCodexQueuedNow(want string, entries []codexQueueEntry) (codexQueueEntry, error) {
	if want == "" {
		return codexQueueEntry{}, refusal("nothing_queued", "Nothing is queued for the Codex conversation any more.", nil)
	}
	if len(entries) == 0 {
		return codexQueueEntry{}, refusal("send_now_unsupported", "This Codex surface keeps its queue in the terminal, so Persona cannot send it now without risking a duplicate.", nil)
	}
	var matches []codexQueueEntry
	for _, e := range entries {
		if e.ID == "" {
			continue
		}
		if codexQueueTextMatches(want, e.text()) {
			// Deleting the submission removes ALL of its input, while the steer only carries
			// its text. An entry with an image, skill or other non-text item cannot be reconciled
			// without dropping that input, so refuse it even when its text is the unique match.
			if !e.textOnly() {
				return codexQueueEntry{}, refusal("send_now_unsupported", "The queued Codex entry carries an attachment or non-text input, so Persona cannot safely send only its text and remove it.", nil)
			}
			matches = append(matches, e)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return codexQueueEntry{}, refusal("send_now_unrecognized", "The queued Codex message is not in its app-server queue, so it cannot be sent safely.", nil)
	default:
		return codexQueueEntry{}, refusal("send_now_unrecognized", "Several identical Codex messages are queued; Persona cannot tell which one to send now.", nil)
	}
}

// codexQueueTextMatches compares the queue text Persona projected (parsed from the screen
// or transcript) with the app-server's stored text. Codex prefixes terminal queue rows with
// "↳ " and Persona's parse may trim surrounding whitespace; compare trimmed, and accept a
// projected prefix only when the stored text is longer (a one-line truncation).
func codexQueueTextMatches(projected, stored string) bool {
	p := codexNormalizeQueueText(projected)
	s := codexNormalizeQueueText(stored)
	if p == "" || s == "" {
		return false
	}
	if p == s {
		return true
	}
	const minPrefix = 24
	if len(p) >= minPrefix && len(s) > len(p) && s[:len(p)] == p {
		return true
	}
	if len(s) >= minPrefix && len(p) > len(s) && p[:len(s)] == s {
		return true
	}
	return false
}

func codexNormalizeQueueText(s string) string {
	out := make([]rune, 0, len(s))
	space := false
	for _, r := range s {
		if r == '↳' {
			continue
		}
		if r == ' ' || r == '\n' || r == '\t' || r == '\r' {
			space = true
			continue
		}
		if space && len(out) > 0 {
			out = append(out, ' ')
		}
		space = false
		out = append(out, r)
	}
	return string(out)
}
