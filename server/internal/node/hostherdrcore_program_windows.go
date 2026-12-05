package node

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/nwverse/persona/server/internal/herdrcore"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/shellcmd"
)

const herdrCoreNativeEnv = "PERSONA_HERDR_NATIVE"

func nativeHerdrCoreHost(kind string) bool { return kind == host.HerdrCore }

// Native Claude can discard Enter received in the same input batch as a menu
// movement. Wait for that movement's redraw before sending the next key.
func herdrCoreSendKeys(ctx context.Context, c *herdrcore.Client, pane string, keys ...string) error {
	if len(keys) < 2 || keys[len(keys)-1] != "enter" {
		return c.Keys(ctx, pane, keys...)
	}
	for i, key := range keys {
		moves := i+1 < len(keys) && (key == "down" || key == "up" || key == "tab" || key == "shift+tab")
		before := ""
		if moves {
			before, _ = c.Read(ctx, pane, 0)
		}
		if err := c.Keys(ctx, pane, key); err != nil {
			return err
		}
		if moves {
			changed, stop := context.WithTimeout(ctx, time.Second)
			tick := time.NewTicker(25 * time.Millisecond)
			for {
				text, err := c.Read(changed, pane, 0)
				if err != nil {
					tick.Stop()
					stop()
					return err
				}
				if text != before {
					break
				}
				select {
				case <-changed.Done():
				case <-tick.C:
					continue
				}
				tick.Stop()
				stop()
				return errors.New("Herdr App menu did not redraw after navigation; Enter was not sent")
			}
			tick.Stop()
			stop()
			if err := ctx.Err(); err != nil {
				return err
			}
		}
	}
	return nil
}

func herdrCoreClaudeVersion(ctx context.Context) string {
	path := herdrCoreNativeExecutable("claude")
	if path == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}
	return parseClaudeVersion(string(out))
}

// command is Persona's generated launcher line, before any shell-only prefixes.
// Split removes its quoting without expanding or executing it. Launcher functions
// are resolved by the PowerShell profile; POSIX rc functions must be migrated there.
func (n *Node) prepareHerdrCoreProgram(ctx context.Context, launch host.Launcher, command, expectedSessionID string) (context.Context, error) {
	if _, ok := launch.(*herdrCoreHost); !ok {
		return ctx, nil
	}
	if adoptedPane(ctx) != nil || keptClaimOf(ctx) != nil {
		return ctx, errors.New("native Herdr App starts require a new terminal; start or resume in a new tab")
	}
	segs, ok := shellcmd.Split(command)
	if !ok || len(segs) != 1 || segs[0].Subst || segs[0].Redirect != "" {
		return ctx, errors.New("cannot prepare the Herdr App launcher as program arguments")
	}
	words := segs[0].Words
	env := map[string]string{}
	// terminal.run overlays the core's environment. Blank inherited assistant-only
	// values here; native helpers remove the names before launching their children.
	for _, key := range agentUnsetNames() {
		env[key] = ""
	}
	env["PERSONA_HOME"], env["PERSONA_AGENT"], env[herdrCoreNativeEnv] = n.dir, "1", "1"
	for _, kv := range opGuardEnvList(n.dir) {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	if opGuardActive(n.dir) {
		env["PATH"] = prependPathList(os.Getenv("PATH"), opGuardBinDir(n.dir))
	}
	for len(words) > 0 && shellcmd.AssignRe.MatchString(words[0]) {
		key, value, _ := strings.Cut(words[0], "=")
		// launcherCommandQ uses this form only for the configured Claude profile.
		if key == "CLAUDE_CONFIG_DIR" {
			value = strings.Replace(value, "$HOME", n.home, 1)
		}
		env[key] = value
		words = words[1:]
	}
	if len(words) == 0 {
		return ctx, errors.New("Herdr App launcher has no program")
	}
	argv := append([]string(nil), words...)
	if path := herdrCoreNativeExecutable(words[0]); path != "" {
		argv[0] = path
		// Supported npm Codex shims resolve to their PE executable; other scripts
		// use PowerShell below, retaining literal arguments in an encoded command.
		if strings.EqualFold(filepath.Ext(path), ".cmd") && windowsShellName(path) == "codex.cmd" {
			var e []string
			path, e, err := codexStartProgram(path, true, nil)
			if err != nil {
				return ctx, err
			}
			argv[0] = path
			for _, kv := range e {
				k, v, _ := strings.Cut(kv, "=")
				env[k] = v
			}
		}
	}
	if ext := strings.ToLower(filepath.Ext(argv[0])); ext != ".exe" && ext != ".com" {
		ps, err := herdrCorePowerShell()
		if err != nil {
			return ctx, err
		}
		argv = herdrCorePowerShellArgv(ps, argv)
	}
	if err := codexStartCommandLine(argv); err != nil {
		return ctx, err
	}
	program := &herdrCoreProgram{
		RunOpts:           herdrcore.RunOpts{Argv: argv, Env: env},
		expectedSessionID: expectedSessionID,
	}
	if backend := backendLaunchFrom(ctx); backend != nil {
		program.Cwd = backend.executor.journal.Plan.RootPath
	}
	return context.WithValue(ctx, herdrCoreProgramKey{}, program), nil
}

// Resolve only on disk: starting a terminal must never probe a Git Bash rc file.
func herdrCoreNativeExecutable(name string) string {
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	if name != "claude" && name != "codex" {
		return ""
	}
	for _, path := range []string{
		filepath.Join(userHome(), ".local", "bin", name+".exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "OpenAI", "Codex", "bin", name+".exe"),
	} {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func herdrCorePowerShell() (string, error) {
	if path, err := exec.LookPath("pwsh.exe"); err == nil {
		return path, nil
	}
	for _, path := range []string{
		filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "pwsh.exe"),
		filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
	} {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", fmt.Errorf("Herdr App launcher requires PowerShell; install PowerShell 7 or restore Windows PowerShell")
}

func herdrCoreEncodedCommand(line string) string {
	u := utf16.Encode([]rune(line))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[2*i], b[2*i+1] = byte(v), byte(v>>8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func herdrCorePowerShellArgv(ps string, words []string) []string {
	var quoted []string
	for _, word := range words {
		quoted = append(quoted, powerShellQuote(word))
	}
	// Profiles supply user-defined launchers. Every argument stays literal.
	line := "$ErrorActionPreference = 'Stop'; & " + strings.Join(quoted, " ") + "; if ($null -ne $LASTEXITCODE) { exit $LASTEXITCODE }"
	return []string{ps, "-NoLogo", "-EncodedCommand", herdrCoreEncodedCommand(line)}
}

func herdrCoreFallbackArgv(path string, argv []string) ([]string, error) {
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".exe" || ext == ".com" {
		argv[0] = path
		return argv, nil
	}
	ps, err := herdrCorePowerShell()
	if err != nil {
		return nil, err
	}
	return herdrCorePowerShellArgv(ps, argv), nil
}
