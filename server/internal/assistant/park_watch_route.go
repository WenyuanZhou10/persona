package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// A watch command's approval card (park_watch.go approveParkWatch) goes to an internal reviewer before the owner, never
// to the conversation or Agent that asked for it (docs/assistant/todos.md, "Command-backed parked waits"):
//
//   - the reviewer is the task's supervisor for an Agent's watch, or the reviewer above a supervising conversation
//     (internalReviewer) for one that conversation set up itself;
//   - the reviewer may allow a read-only query (parkWatchReviewable); any other command only the owner allows, so the
//     reviewer declines it or hands it to the owner with ask_escalate;
//   - a reviewer's decline ends the card and authorizes nothing; a card the reviewer leaves past its hold becomes
//     answerable in the owner's app without a push, as a supervising conversation's own permission does (askTick);
//   - the asker may withdraw its own card while nobody has approved it (ask_user_withdraw).
//
// An approval, whoever gave it, covers only the exact computer and command and is reused by later watches.

// parkWatchReviewer is who reviews ask's watch command first; "" when nobody but the asker could.
func (s *Service) parkWatchReviewer(ctx context.Context, ask parkWatchAsk) string {
	to := ""
	if ask.Agent {
		to = s.taskReceiver(ctx, ask.Todo)
	} else {
		to, _ = s.internalReviewer(ctx, proto.Interaction{MachineID: ask.Machine, SessionID: ask.Session})
	}
	if to == ask.Session {
		return ""
	}
	return to
}

// reviewerMachine is the computer conversation id runs on, as internalReviewer routes to it.
func (s *Service) reviewerMachine(ctx context.Context, id string) string {
	cfg := s.settings(ctx)
	switch {
	case id != "" && id == cfg.Main:
		return s.canonical(cfg.mainRouteMachine())
	case id != "" && id == cfg.BackgroundSupervisor:
		return s.canonical(cmp.Or(cfg.BackgroundSupervisorMachineID, cfg.MachineID))
	}
	return s.canonical(s.conversationMachine(ctx, id, ""))
}

// parkWatchQuery is one program's read-only queries a reviewer may approve: its subcommand paths and the options they
// may carry. Anything else, a program not listed included, stays the owner's: what a program does with arguments it
// does not know cannot be read from their words. Operators approve their own tools with park_watch.read_only_commands.
type parkWatchQuery struct {
	subcommands [][]string
	options     []string
}

var parkWatchQueries = map[string]parkWatchQuery{
	"gh": {subcommands: [][]string{{"pr", "view"}, {"pr", "checks"}, {"pr", "list"}, {"pr", "status"}, {"run", "view"},
		{"run", "list"}, {"issue", "view"}, {"issue", "list"}, {"release", "view"}, {"release", "list"}, {"repo", "view"}},
		options: []string{"--repo", "-R", "--json", "--limit", "-L", "--state", "-s", "--branch", "-b", "--status",
			"--workflow", "-w", "--author", "-A", "--label", "-l", "--head", "-H", "--base", "-B", "--required", "--attempt"}},
	"kubectl": {subcommands: [][]string{{"get"}, {"describe"}, {"logs"}, {"top", "pod"}, {"top", "node"}},
		options: []string{"-n", "--namespace", "-l", "--selector", "-o", "--output", "--context", "--tail", "--since",
			"-A", "--all-namespaces", "--field-selector", "-c", "--container", "--no-headers"}},
	"git": {subcommands: [][]string{{"status"}, {"log"}, {"show"}, {"diff"}, {"rev-parse"}, {"ls-remote"}, {"describe"}},
		options: []string{"--oneline", "-n", "--max-count", "--porcelain", "--short", "--stat", "--name-only",
			"--name-status", "--no-patch", "--no-decorate", "--exit-code", "--quiet", "--heads", "--tags", "--refs",
			"--abbrev-ref", "--verify", "--always"}},
	// No `systemctl show` or `docker inspect`: they print environments, which watches never read (/proc/*/environ).
	"systemctl": {subcommands: [][]string{{"status"}, {"is-active"}, {"is-failed"}},
		options: []string{"--user", "--no-pager"}},
	"docker": {subcommands: [][]string{{"ps"}, {"logs"}, {"images"}},
		options: []string{"-a", "--all", "--filter", "--tail", "-n", "--since", "-q", "--quiet", "--no-trunc"}},
}

// parkWatchReviewable reports whether command is a read-only query its internal reviewer may approve: one plain
// command (no pipeline, shell syntax or quoted argument) that is a listed program's read-only subcommand with only its
// listed options. Commands that need no approval at all, or are refused outright, are not reviewable.
func parkWatchReviewable(command string) bool {
	if risk, _ := classifyParkWatchCommand(command); risk != "high" {
		return false
	}
	stages, problem := parkWatchWords(command)
	if problem != "" || len(stages) != 1 {
		return false
	}
	words := stages[0]
	q, ok := parkWatchQueries[words[0]]
	if !ok {
		return false
	}
	for _, word := range words[1:] {
		if !parkWatchMatch(`[a-zA-Z0-9_./:@%+~=,-]+`, word) {
			return false
		}
	}
	rest := []string(nil)
	for _, sub := range q.subcommands {
		if len(words) > len(sub) && slices.Equal(words[1:1+len(sub)], sub) || len(words) == 1+len(sub) && slices.Equal(words[1:], sub) {
			rest = words[1+len(sub):]
			ok = true
			break
		}
		ok = false
	}
	if !ok {
		return false
	}
	for _, word := range rest {
		if strings.HasPrefix(word, "-") && !slices.Contains(q.options, strings.SplitN(word, "=", 2)[0]) {
			return false
		}
	}
	return true
}

// parkWatchSummary is the card's first screen: the direction and task it is for, the computer and the exact command,
// what the watch waits for, and who decides it. scope is parkWatchScopeReviewer, parkWatchScopeOwner, or "" for a
// card no reviewer sees first.
func (s *Service) parkWatchSummary(ctx context.Context, ask parkWatchAsk, w *parkWatch, scope string) string {
	l := s.lang(ctx)
	waiting := []string{}
	for _, part := range []string{ask.Target, ask.Wake} {
		if part = clip(oneLine(part), 160); part != "" {
			waiting = append(waiting, part)
		}
	}
	if len(waiting) == 0 {
		if reason := clip(oneLine(ask.Reason), 200); reason != "" {
			waiting = append(waiting, reason)
		}
	}
	args := i18n.Args{
		"direction": s.parkWatchDirection(ctx, ask.Todo),
		"task":      cmp.Or(clip(oneLine(ask.Todo.Title), 120), ask.Todo.ID),
		"computer":  s.machineName(w.Machine),
		"command":   w.Command,
		"waiting":   cmp.Or(strings.Join(waiting, " · "), i18n.T(l, "assistant-schedule.watch_review_waiting_unknown")),
	}
	key := "assistant-schedule.watch_review_direct"
	switch scope {
	case parkWatchScopeReviewer:
		key = "assistant-schedule.watch_review_reviewer"
	case parkWatchScopeOwner:
		key = "assistant-schedule.watch_review_owner"
	}
	return i18n.T(l, key, args)
}

// parkWatchDirection is the name of the direction task t belongs to, or the main conversation's label when none.
func (s *Service) parkWatchDirection(ctx context.Context, t Todo) string {
	cfg := s.settings(ctx)
	labels := s.todoDirectionLabels(ctx, cfg)
	name := strings.TrimSpace(labels[t.DirectionID])
	if name == "" && t.Supervision != nil {
		name = strings.TrimSpace(labels[t.Supervision.Supervisor])
	}
	if name == "" {
		return i18n.T(s.lang(ctx), "assistant-schedule.watch_review_no_direction")
	}
	return clip(oneLine(name), 80)
}

// parkWatchReviewInput is card ix's binding when it is a watch command card that goes to a reviewer first.
func parkWatchReviewInput(ix proto.Interaction) (parkWatchPermission, bool) {
	var in parkWatchPermission
	if ix.ToolName != "park_watch" || ix.Kind != proto.IxPermission || ix.DecisionClass.Valid() ||
		json.Unmarshal(ix.ToolInput, &in) != nil || in.Reviewer == "" || in.Requester != ix.SessionID || in.Reviewer == in.Requester {
		return parkWatchPermission{}, false
	}
	return in, true
}

// routeParkWatchCard hands a new watch command card to its reviewer, with the hold a supervising conversation's own
// permission has: past it, the card becomes answerable in the owner's app. It runs before every other route, so no
// standing authorization, delegation or task ladder answers it for the reviewer. false: not such a card.
func (s *Service) routeParkWatchCard(ix proto.Interaction) bool {
	in, ok := parkWatchReviewInput(ix)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if s.wasEscalated(ctx, ix) {
		s.tell(ix) // the reviewer handed it to the owner before a restart
		return true
	}
	to := in.Reviewer
	home := s.reviewerMachine(ctx, to)
	s.fleet.mu.Lock()
	p := s.fleet.interactions[ix.ID]
	if p == nil || p.claimed || p.told || !p.ix.CreatedAt.Equal(ix.CreatedAt) || p.route != nil {
		s.fleet.mu.Unlock()
		return true // a stale announcement never becomes owner work
	}
	now := time.Now()
	remaining := ix.ExpiresAt.Sub(now)
	if home == "" || remaining <= 2*superviseTick {
		// No computer to reach the reviewer on, or no time left for it: the owner's app, without a push.
		p.ix.Delegating = false
		shown := p.ix
		s.fleet.mu.Unlock()
		s.show(shown)
		s.workEvent(ix.MachineID, ix.SessionID, "ask_internal_unavailable", map[string]any{"id": ix.ID, "source": cardParkWatchApproval, "to": to})
		return true
	}
	p.route = &askRoute{todo: "", machine: home, ladder: []string{to}, routedAt: now, since: now, held: now,
		standaloneUntil: now.Add(min(askHoldFor, remaining/2))}
	p.ix.Delegating = true
	shown := p.ix
	s.fleet.mu.Unlock()
	s.show(shown)
	msg := routedCardRelay(ix, cardParkWatchApproval, now, prompts.RoutedCard{Language: string(s.lang(ctx))})
	if _, err := s.queueRelayDurable(to, msg); err != nil {
		// The reviewer cannot be told: the card is the owner's in the app, never silently lost.
		s.fleet.mu.Lock()
		if p := s.fleet.interactions[ix.ID]; p != nil && p.route != nil && p.route.routedAt.Equal(now) {
			p.route, p.ix.Delegating = nil, false
			shown = p.ix
		}
		s.fleet.mu.Unlock()
		s.show(shown)
		s.workEvent(ix.MachineID, ix.SessionID, "ask_internal_delivery_failed", map[string]any{"id": ix.ID, "to": to, "reason": "queue_not_durable"})
		return true
	}
	s.drainAfter(home, to, 0)
	s.publish(ctx)
	s.workEvent(ix.MachineID, ix.SessionID, "ask_routed_nonowner", map[string]any{"to": to, "source": cardParkWatchApproval, "kind": ix.Kind, "id": ix.ID})
	return true
}

// answerParkWatchCard is interaction_answer on a watch command card by conversation self: only the reviewer it is
// held by (or the main conversation above it) answers, never the asker; only a read-only query is the reviewer's to
// allow.
func (s *Service) answerParkWatchCard(ctx context.Context, self string, ix proto.Interaction, in parkWatchPermission, machine, session string, allow *bool, reason string) (string, error) {
	if self == "" || self == in.Requester || self == ix.SessionID {
		return "", errors.New("the conversation that asked for this watch cannot answer its own approval")
	}
	if _, routed := s.routedTo(ix.ID, self, s.isMain(ctx, self)); !routed {
		return "", fmt.Errorf("interaction %s was not handed to you: only its internal reviewer answers it, or the user in the app", ix.ID)
	}
	if ix.MachineID != machine || ix.SessionID != session || !time.Now().Before(ix.ExpiresAt) {
		return "", errors.New("internal interaction source changed or expired")
	}
	if allow != nil && *allow && in.Scope != parkWatchScopeReviewer {
		return "", fmt.Errorf("interaction %s is a watch command that is not a read-only query: only the user allows it; decline it, or hand it to them with ask_escalate (interaction_id %s), with your recommendation", ix.ID, ix.ID)
	}
	return s.answerApprovalCard(ctx, self, ix, allow, reason)
}
