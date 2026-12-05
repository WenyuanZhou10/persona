package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
)

// Codex 0.172 hooks/list uses data, command metadata and path/message errors.
type codexHooksListEntry struct {
	Cwd      string                           `json:"cwd"`
	Hooks    []json.RawMessage                `json:"hooks"`
	Errors   []struct{ Path, Message string } `json:"errors"`
	Warnings []string                         `json:"warnings"`
}

func (c *codexRemote) codexHooksTrust(ctx context.Context) ([]codexHooksListEntry, error) {
	c.mu.Lock()
	wire, ready := c.wire, c.ready
	c.mu.Unlock()
	if !ready || wire == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, doctorDialTimeout)
	defer cancel()
	var reply struct {
		Data *[]codexHooksListEntry `json:"data"`
	}
	err := wire.call(ctx, "hooks/list", map[string]any{"cwds": []string{}}, &reply)
	var rpcErr *codexError
	if errors.As(err, &rpcErr) && rpcErr.Code == -32601 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if reply.Data == nil {
		return nil, fmt.Errorf("hooks/list: missing data")
	}
	return *reply.Data, nil
}

func codexHooksTrustIssues(entries []codexHooksListEntry, home string, lang i18n.Lang, installed bool) []string {
	var issues []string
	found := false
	path := filepath.Join(home, "hooks.json")
	for _, entry := range entries {
		persona := false
		for _, raw := range entry.Hooks {
			if !personaCodexHook(raw) {
				continue
			}
			persona, found = true, true
			var hook struct {
				EventName, TrustStatus, HandlerType string
				Async, Enabled                      bool
				TimeoutSec                          int
			}
			_ = json.Unmarshal(raw, &hook)
			if hook.TrustStatus != "trusted" && hook.TrustStatus != "managed" {
				issues = append(issues, i18n.T(lang, "node-doctor.codex_hooks_trust", i18n.Args{"path": path, "status": hook.TrustStatus}))
			}
			if !hook.Enabled || !hook.Async || hook.HandlerType != "command" || hook.TimeoutSec <= 0 || hook.TimeoutSec > 5 ||
				strings.EqualFold(hook.EventName, "PermissionRequest") {
				issues = append(issues, i18n.T(lang, "node-doctor.codex_hooks_unsafe", i18n.Args{"path": path}))
			}
		}
		for _, err := range entry.Errors {
			errorPath := err.Path
			if !filepath.IsAbs(errorPath) {
				errorPath = filepath.Join(home, errorPath)
			}
			if realPath(errorPath) == realPath(path) || err.Path == "" && persona {
				issues = append(issues, i18n.T(lang, "node-doctor.codex_hooks_load_error", i18n.Args{"path": path}))
			}
		}
		if persona && len(entry.Warnings) > 0 {
			issues = append(issues, i18n.T(lang, "node-doctor.codex_hooks_load_error", i18n.Args{"path": path}))
		}
	}
	if installed && !found {
		issues = append(issues, i18n.T(lang, "node-doctor.codex_hooks_not_loaded", i18n.Args{"path": path}))
	}
	return issues
}
