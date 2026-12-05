package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/osproc"
)

const codexDaemonRestartInterval = time.Minute

func codexDaemonRestart(ctx context.Context, home string) error {
	cli := codexAppCLIOnDisk()
	if cli == "" {
		return exec.ErrNotFound
	}
	cmd := exec.CommandContext(ctx, cli, "app-server", "daemon", "restart")
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "CODEX_HOME=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "CODEX_HOME="+home)
	cmd.WaitDelay = time.Second
	return cmd.Run()
}

// Keep the original refusal on any uncertainty. Reserve even failed attempts so discovery cannot loop.
func (n *Node) healCodexDaemonSocket(ctx context.Context, home string) error {
	home = canonicalCodexHome(home, n.home)
	gone := codexDaemonSocketGone(home)
	if gone == nil {
		return nil
	}
	r := n.codices
	if r == nil || ctx.Err() != nil || n.codexHomeHasActiveTurn(home) {
		return gone
	}
	r.mu.Lock()
	if time.Since(r.daemonRestarts[home]) < codexDaemonRestartInterval {
		r.mu.Unlock()
		return gone
	}
	if r.daemonRestarts == nil {
		r.daemonRestarts = map[string]time.Time{}
	}
	r.daemonRestarts[home] = time.Now()
	r.mu.Unlock()
	// Recheck after reserving: a hook or daemon notification may have arrived during the first scan.
	if n.codexHomeHasActiveTurn(home) || ctx.Err() != nil {
		return gone
	}
	restart := n.codexDaemonRestart
	if restart == nil {
		restart = codexDaemonRestart
	}
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := restart(rctx, home); err != nil {
		n.logf("codex daemon restart: %v", err)
		return gone
	}
	if codexDaemonSocketGone(home) != nil {
		return gone
	}
	// Drop only this home's stale connections; the daemon has disconnected them already.
	var remotes []*codexRemote
	r.mu.Lock()
	for id, c := range r.remotes {
		if canonicalCodexHome(c.spec.Home, n.home) == home {
			remotes = append(remotes, c)
			delete(r.remotes, id)
			delete(r.retries, id)
		}
	}
	r.mu.Unlock()
	for _, c := range remotes {
		c.close()
	}
	select {
	case r.reconnect <- struct{}{}:
	default:
	}
	n.notifyCodex()
	return nil
}

// A shared app-server daemon (0.163 and later) that is still running but whose control socket is gone takes no new
// client: every plain `codex` then exits with "failed to connect to …/app-server-control.sock: No such file or
// directory", printing the tail of the daemon's own log first (old lines, other ports), and a start from the phone
// waits its full minute for a thread that never comes. The socket lives in /tmp (codex-daemon-<uid>), where a cleanup
// can remove it under a daemon that runs for weeks (2026-11-14). The daemon keeps its existing clients, so a
// `codex exec` check and the node's own connection still work; only new TUIs fail.

// codexOnSharedDaemon: a start with argv runs its thread on the shared daemon (plain codex or an alias without the
// flags that keep it in its own process, and not on an app-server of its own). A managed launcher (personad launch)
// passes its provider with -c and runs in its own process.
func (n *Node) codexOnSharedDaemon(argv []string) bool {
	return len(argv) > 0 && argv[0] != n.bin && codexOwnProcess(argv) == "" && !codexOnRemote(argv)
}

// codexDaemonSocketGone reports a missing control socket target while a daemon PID file names a live process
// of this user. The error names the fix. Without a daemon or a dangling Codex alias, it returns nil.
func codexDaemonSocketGone(home string) error {
	if home == "" {
		return nil
	}
	alias := filepath.Join(home, "app-server-control", "app-server-control.sock")
	st, err := os.Lstat(alias)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return nil // no alias: no 0.163 daemon here, or a plain socket whose absence codex reports itself
	}
	if _, err := codexSocketPath(alias); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if !codexHasLiveDaemonPID(home) {
		return nil // no daemon running: codex starts one and makes the socket again
	}
	return refusal("codex_daemon_socket_gone",
		"这台电脑上 Codex 的共享 app-server 还在运行，但它的控制 socket（/tmp/codex-daemon-*）已经不在了（多半是 /tmp 被清理过），新开的 Codex 都连不上它。"+
			"在这台电脑上运行 `codex app-server daemon restart` 后再试（会断开挂在它上面的 Codex 会话，会话记录还在，可以恢复）。", nil)
}

func codexHasLiveDaemonPID(home string) bool {
	state := filepath.Join(home, "app-server-daemon")
	// Codex writes daemon.pid for a daemon-owned install and app-server.pid for standalone installs.
	// The check only informs the hint; Codex verifies process identity for lifecycle operations.
	for _, name := range []string{"daemon.pid", "app-server.pid"} {
		b, err := os.ReadFile(filepath.Join(state, name))
		if err != nil {
			continue
		}
		var record struct {
			PID int32 `json:"pid"`
		}
		if json.Unmarshal(b, &record) == nil && osproc.AliveMine(int(record.PID)) {
			return true
		}
	}
	return false
}
