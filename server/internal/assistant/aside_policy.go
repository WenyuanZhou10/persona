package assistant

import (
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// A side chat of an assistant conversation (OriginAside, aside.go; docs/assistant/assistant.md "Side chats") is
// read-only for every Persona tool, whatever conversation it was opened from: the main chat, a direction's lead or an
// ordinary chat. It may read the knowledge base, the Agents, the conversations, the to-dos and the phone, never send a
// message, start, steer, plan or review work, ask the owner through a card, schedule, or change a to-do, a setting or the
// knowledge base. Its one write path is the owner's own: they bring a reply back to the conversation it was opened from
// as their own message. The rule is enforced here, on the manager's tool entry points (mcp.call and mcp.tools), from
// the conversation's origin; the side chat's note only explains it.
//
// The list is closed: a tool not named here is refused, so a newly added outbound, delegation or settings tool can
// never become a side chat's bypass merely because this list was written before it.

// toolSetAside is the tool set a side chat's process names (PERSONA_TOOL_SET, mcp.tools tool_set), before the
// manager's origin book may know the conversation (a Codex side, which picks its own id at its start).
const toolSetAside = "aside"

// asideReadOnlyTools are the assistant-owned tools a side chat may call. They read Persona's own state and change
// nothing anyone else sees.
var asideReadOnlyTools = map[string]bool{
	"kb_search": true, "kb_list": true, "kb_get": true, "kb_history_status": true,
	"machines_list": true, "agents_list": true, "agent_read": true,
	"conversations_list": true, "conversation_read": true, "view_get": true, expandEventTool: true,
	"todo_list": true, "todo_get": true, "repositories_list": true, "repository_get": true, "todo_repositories_get": true,
	"list_followups": true, "list_places": true, "model_profiles_list": true, "model_profile_get": true,
}

// asideToolAllowed: a side chat may call tool name. The phone's reads are the Inbox's (inboxReadOnlyPhoneTools); an
// extension's tool is allowed only when it registered it as read-only.
func (s *Service) asideToolAllowed(name string) bool {
	if asideReadOnlyTools[name] || inboxReadOnlyPhoneTools[name] {
		return true
	}
	if s.ext != nil {
		if known, readOnly := s.ext.ToolAccess(name); known && readOnly {
			return true
		}
	}
	return false
}

// isAsideModelCall: the call comes from a side chat. The node's attested origin goes first (it covers the window before
// the manager's book has a Codex side, which picks its own id), then the tool set its process named, then the book. A
// recorded side never turns into an ordinary conversation for a missing or different hint, and an unreadable book is
// not evidence of an ordinary one: the call is taken for a side's (fail closed), as the Inbox's policy does.
func (s *Service) isAsideModelCall(ctx context.Context, machine, session, originHint string) bool {
	if originHint == OriginAside || toolSetOf(ctx) == toolSetAside {
		return true
	}
	aside, known := s.asideOrigin(ctx, machine, session)
	return aside || !known
}

// asideOrigin reads whether conversation id on machine is a side chat from the origin book, and its parent's public
// id. known is false only while the book cannot be read.
func (s *Service) asideOrigin(ctx context.Context, machine, id string) (aside, known bool) {
	_, aside, known = s.asideParent(ctx, machine, id)
	return aside, known
}

// asideParent is the conversation side chat id was opened from (its origin_ref), when id is one.
func (s *Service) asideParent(ctx context.Context, machine, id string) (parent string, aside, known bool) {
	if id == "" {
		return "", false, true
	}
	b := &s.origins
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.originsLocked(ctx) {
		return "", false, false
	}
	o := b.m[id]
	if o == nil || o.Origin != OriginAside {
		return "", false, true
	}
	if machine != "" && o.MachineID != "" && !s.sameMachine(machine, o.MachineID) {
		return "", false, true
	}
	return o.Ref, true, true
}

// isAside: conversation id is a side chat as far as the book tells (false while it cannot be read; the tool policy
// above treats that case on its own).
func (s *Service) isAside(ctx context.Context, id string) bool {
	_, aside, _ := s.asideParent(ctx, "", id)
	return aside
}

// asideModelRefusal refuses a side chat's call of a tool it may not use. It applies to the model's and the node's
// entry points only: the owner's own confirmed actions do not run as a side chat's.
// assistant: the call is an assistant conversation's (an Agent's never runs as a side chat's).
func (s *Service) asideModelRefusal(ctx context.Context, machine, session, originHint, name string, assistant bool) (proto.ToolResult, bool) {
	if !assistant && originHint != OriginAside {
		return proto.ToolResult{}, false
	}
	if !s.isAsideModelCall(ctx, machine, session, originHint) || s.asideToolAllowed(name) {
		return proto.ToolResult{}, false
	}
	if strings.TrimSpace(name) == "" {
		name = "this tool"
	}
	return proto.TextResult(i18n.T(s.lang(ctx), "assistant-aside.tool_refused", i18n.Args{"tool": name}), true), true
}

// asideListing: conversation session lists a side chat's tools: its process named the side's tool set, or the book
// says it is one. Unlike a call, a list is not narrowed while the book cannot be read: the call is refused anyway.
func (s *Service) asideListing(ctx context.Context, machine, session string) bool {
	if toolSetOf(ctx) == toolSetAside {
		return true
	}
	aside, known := s.asideOrigin(ctx, machine, session)
	return aside && known
}

// asideTools narrows a side chat's tool list to what it may call, in the list's own order.
func (s *Service) asideTools(list []proto.Tool) []proto.Tool {
	return slices.DeleteFunc(list, func(t proto.Tool) bool { return !s.asideToolAllowed(t.Name) })
}
