package node

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

const CodexHookCommand = "codex-hook"

// codexHookReport forwards identity and lifecycle only. Prompts and tool contents stay in Codex.
type codexHookReport struct {
	SessionID           string    `json:"session_id"`
	TranscriptPath      string    `json:"transcript_path,omitempty"`
	Cwd                 string    `json:"cwd,omitempty"`
	Event               string    `json:"hook_event_name"`
	Tool                string    `json:"tool_name,omitempty"`
	ToolUseID           string    `json:"tool_use_id,omitempty"`
	TurnID              string    `json:"turn_id,omitempty"`
	AgentID             string    `json:"agent_id,omitempty"`
	AgentTranscriptPath string    `json:"agent_transcript_path,omitempty"`
	Home                string    `json:"codex_home,omitempty"`
	Terminal            string    `json:"term_session_id,omitempty"`
	OrcaHandle          string    `json:"orca_terminal_handle,omitempty"`
	ParentPID           int       `json:"parent_pid,omitempty"`
	ShellParentPID      int       `json:"shell_parent_pid,omitempty"`
	At                  time.Time `json:"observed_at"`
}

// RunCodexHook is invoked by an async hook. Its deadline covers stdin and the socket, and it produces no output.
func RunCodexHook(ctx context.Context, args []string, stdin io.Reader, getenv func(string) string) {
	if len(args) == 2 && args[0] == nodeclient.HomeFlag {
		_ = os.Setenv("PERSONA_HOME", args[1])
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	at, pid := time.Now(), os.Getppid()
	read := make(chan codexHookReport, 1)
	go func() {
		defer close(read)
		var report codexHookReport
		if json.NewDecoder(io.LimitReader(stdin, 1<<20)).Decode(&report) == nil {
			read <- report
		}
	}()
	var report codexHookReport
	select {
	case report = <-read:
	case <-ctx.Done():
		return
	}
	if !rolloutUUID(report.SessionID) {
		return
	}
	report.Home, report.Terminal = getenv("CODEX_HOME"), getenv("TERM_SESSION_ID")
	report.OrcaHandle = getenv(orcaTerminalHandleEnv)
	report.ParentPID, report.At = pid, at
	report.ShellParentPID = codexHookShellParent(pid)
	pane := nodeclient.HookPane(getenv)
	if pane == "" {
		if id := getenv("ORCA_PANE_ID"); id != "" {
			pane = host.PaneRef{Kind: host.Orca, ID: id}.String()
		} else {
			pane = tmuxPaneOf(getenv(tmuxPaneEnv), tmuxSocket(getenv(tmuxEnv)))
		}
	}
	if body, err := json.Marshal(report); err == nil {
		_, _ = nodeclient.Dial(ctx, nodeclient.Request{Kind: nodeclient.CodexHookKind, Input: body, Pane: pane, ReportOnly: true})
	}
}

var codexHookShellParent = func(int) int { return 0 }
