package node

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"github.com/tailscale/go-winio"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/nwverse/persona/server/internal/host"
)

func nativeFakeHC(t *testing.T) *fakeHC {
	t.Helper()
	f := &fakeHC{sock: `\\.\pipe\persona-hc-test-` + newUUID(), screen: map[string]string{}, on: map[string]func(map[string]any) any{}, subbed: make(chan struct{}, 8), docVer: 1}
	ln, err := winio.ListenPipe(f.sock, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) { f.serveConn(c) }(c)
		}
	}()
	return f
}

func TestHerdrCoreNativeProgramTransport(t *testing.T) {
	hc := nativeFakeHC(t)
	h := hcHost(hc)
	dir := t.TempDir()
	n := &Node{dir: dir, home: dir}
	exe := filepath.Join(dir, "native agent.exe")
	if err := os.WriteFile(exe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	hc.doc = appDoc(dir)
	hc.handle("terminal.run", func(p map[string]any) any {
		return map[string]any{"address": "t77", "argv": p["argv"], "cwd": p["cwd"], "state": "live"}
	})
	want := []string{exe, "--settings", "C:\\space & ' quote\\settings.json", "--resume", sidA}
	var quoted []string
	for _, word := range want {
		quoted = append(quoted, shellQuote(word))
	}
	ctx, err := n.prepareHerdrCoreProgram(context.Background(), h, "CLAUDE_CONFIG_DIR="+shellQuote(dir)+" "+strings.Join(quoted, " "), sidA)
	if err != nil {
		t.Fatal(err)
	}
	c, err := h.CreateSpaceEnv(ctx, dir, "test", startShellEnv)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.settleShell(ctx, c.Pane.String()); err != nil {
		t.Fatal(err)
	}
	typed, err := n.typeStart(ctx, h, c, "", sidA, "this must never reach a shell", windowsPowerShellPane)
	if err != nil {
		t.Fatal(err)
	}
	typed.done()
	if err := typed.again(ctx); err == nil {
		t.Fatal("replayed native start")
	}
	if calls := hc.trace("terminal.send", "terminal.read", "terminal.keys"); len(calls) != 0 {
		t.Fatalf("shell traffic: %v", calls)
	}
	var got struct {
		Argv     []string          `json:"argv"`
		Env      map[string]string `json:"env"`
		Keep     bool              `json:"keep"`
		NoParent bool              `json:"no_parent"`
		Cwd      string            `json:"cwd"`
	}
	runs := hc.trace("terminal.run")
	if len(runs) != 1 {
		t.Fatal(runs)
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(runs[0], "terminal.run ")), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Argv, want) || got.Keep || !got.NoParent || got.Cwd != dir {
		t.Fatalf("run: %+v", got)
	}
	for key, value := range map[string]string{"PERSONA_HOME": dir, "PERSONA_AGENT": "1", "CLAUDE_CONFIG_DIR": dir, "PERSONA_HERDR_NATIVE": "1", "TERM_PROGRAM": "ghostty", "CLAUDECODE": ""} {
		if v, ok := got.Env[key]; !ok || v != value {
			t.Errorf("env %s = %q, present %v", key, v, ok)
		}
	}
}

func TestHerdrCoreNativeManagedAndCodexHelper(t *testing.T) {
	h := hcHost(nativeFakeHC(t))
	dir := t.TempDir()
	exe := filepath.Join(dir, "personad.exe")
	if err := os.WriteFile(exe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	n := &Node{dir: dir, home: dir, bin: exe}
	for _, tail := range [][]string{{"launch", "provider", "--resume", sidA}, {"codex-start", filepath.Join(dir, "start.json")}} {
		cmd := shellQuote(exe)
		for _, arg := range tail {
			cmd += " " + shellQuote(arg)
		}
		ctx, err := n.prepareHerdrCoreProgram(context.Background(), h, cmd, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := herdrCoreProgramIn(ctx).Argv; !reflect.DeepEqual(got, append([]string{exe}, tail...)) {
			t.Fatal(got)
		}
	}
	// Other engines retain their exact existing shell launch path.
	ctx, err := n.prepareHerdrCoreProgram(context.Background(), &herdrHost{}, "arbitrary shell syntax; untouched", "")
	if err != nil || herdrCoreProgramIn(ctx) != nil {
		t.Fatalf("other host changed: %v", err)
	}
	for _, command := range []string{"claude; echo extra", "claude > output", "claude $(echo bad)"} {
		if _, err := n.prepareHerdrCoreProgram(context.Background(), h, command, ""); err == nil {
			t.Fatalf("accepted %q", command)
		}
	}
}

func TestHerdrCoreNativePowerShellFallback(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"pwsh.exe", "powershell.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	n := &Node{dir: dir, home: dir}
	ctx, err := n.prepareHerdrCoreProgram(context.Background(), hcHost(nativeFakeHC(t)), "custom-launcher --model "+shellQuote("x' & $()\nnext"), "")
	if err != nil {
		t.Fatal(err)
	}
	argv := herdrCoreProgramIn(ctx).Argv
	if argv[0] != filepath.Join(dir, "pwsh.exe") || argv[2] != "-EncodedCommand" {
		t.Fatal(argv)
	}
	b, err := base64.StdEncoding.DecodeString(argv[3])
	if err != nil {
		t.Fatal(err)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	line := string(utf16.Decode(u))
	if !strings.Contains(line, "& 'custom-launcher' '--model' 'x'' & $()\nnext'") || strings.Contains(line, "bash") {
		t.Fatal(line)
	}
	if err := os.Remove(filepath.Join(dir, "pwsh.exe")); err != nil {
		t.Fatal(err)
	}
	// The system fallback is located by SystemRoot, independent of PATH.
	root := filepath.Join(dir, "system")
	ps := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if err := os.MkdirAll(filepath.Dir(ps), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ps, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SystemRoot", root)
	t.Setenv("ProgramFiles", filepath.Join(dir, "absent"))
	if got, err := herdrCorePowerShell(); err != nil || got != ps {
		t.Fatalf("fallback %q: %v", got, err)
	}
}

func TestHerdrCoreNativeFinishedPrompt(t *testing.T) {
	hc := nativeFakeHC(t)
	h := hcHost(hc)
	hc.setTerminals(map[string]any{"address": "t1", "state": "finished"})
	if err := h.Prompt(context.Background(), host.PaneRef{Kind: host.HerdrCore, ID: "t1"}, "must not run"); err == nil {
		t.Fatal("sent into exited program")
	}
	if len(hc.trace("terminal.send")) != 0 {
		t.Fatal("sent after exit")
	}
}

func TestHerdrCoreNativeColdCodexDiscovery(t *testing.T) {
	n := &Node{dir: t.TempDir(), home: t.TempDir()}
	ctx := withStartHost(context.Background(), host.HerdrCore)
	// A cold lookup must return the built-in without loading a POSIX rc catalog.
	launcherCache.Lock()
	at := launcherCache.at
	launcherCache.at = time.Time{}
	launcherCache.Unlock()
	t.Cleanup(func() { launcherCache.Lock(); launcherCache.at = at; launcherCache.Unlock() })
	argv, ok := n.codexLauncher(ctx, "codex")
	if !ok || len(argv) == 0 {
		t.Fatalf("native Codex not found: %v", argv)
	}
	launcherCache.Lock()
	loaded := !launcherCache.at.IsZero()
	launcherCache.Unlock()
	if loaded {
		t.Fatal("native start loaded the shell launcher catalog")
	}
}

func TestHerdrCoreNativeDialogKeys(t *testing.T) {
	hc := nativeFakeHC(t)
	h := hcHost(hc)
	hc.setScreen("t1", "No selected")
	hc.handle("terminal.keys", func(p map[string]any) any {
		keys := p["keys"].([]any)
		if len(keys) != 1 {
			t.Errorf("batched keys: %v", keys)
		}
		if keys[0] == "down" {
			hc.setScreen("t1", "Yes selected")
		}
		return map[string]any{}
	})
	if err := h.SendKeys(context.Background(), host.PaneRef{Kind: host.HerdrCore, ID: "t1"}, "down", "enter"); err != nil {
		t.Fatal(err)
	}
	calls := hc.trace("terminal.keys")
	if len(calls) != 2 || !strings.Contains(calls[0], `"down"`) || !strings.Contains(calls[1], `"enter"`) {
		t.Fatal(calls)
	}
}
