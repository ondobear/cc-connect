//go:build !no_codex && !no_claudecode

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/config"
	"github.com/chenhg5/cc-connect/core"
)

// The helper exercises the real exec adapter, including argument propagation
// and stdin, without contacting a provider or opening a user's actual thread.
func TestSessionAgentCLIHelper(t *testing.T) {
	if os.Getenv("CC_TEST_SESSION_RESUME") != "yes" {
		t.Skip("helper subprocess only")
	}
	args := os.Args[slices.Index(os.Args, "--")+1:]
	wd, err := os.Getwd()
	prompt, readErr := io.ReadAll(os.Stdin)
	if err != nil || readErr != nil || !strings.Contains(string(prompt), "return from selected thread") ||
		len(args) < 4 || args[0] != "exec" || args[1] != "resume" || !slices.Contains(args, "thread-abc") ||
		filepath.Base(wd) != "sub-project" || !slices.Contains(args, "--json") ||
		slices.Contains(args, "--model") || slices.Contains(args, "--dangerously-bypass-approvals-and-sandbox") {
		fmt.Fprintln(os.Stderr, "wrong resume invocation:", wd, args)
		os.Exit(2)
	}
	fmt.Println("{\"type\":\"thread.started\",\"thread_id\":\"thread-abc\"}")
	fmt.Println("{\"type\":\"turn.started\"}")
	fmt.Println("{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"adapter reached selected thread\"}}")
	fmt.Println("{\"type\":\"turn.completed\"}")
	os.Exit(0)
}

type sessionAgentTestPlatform struct{ replies chan string }

func (*sessionAgentTestPlatform) Name() string                    { return "local-test" }
func (*sessionAgentTestPlatform) Start(core.MessageHandler) error { return nil }
func (*sessionAgentTestPlatform) Stop() error                     { return nil }
func (p *sessionAgentTestPlatform) Reply(_ context.Context, _ any, text string) error {
	p.replies <- text
	return nil
}
func (p *sessionAgentTestPlatform) Send(ctx context.Context, reply any, text string) error {
	return p.Reply(ctx, reply, text)
}

func (p *sessionAgentTestPlatform) request(t *testing.T, engine *core.Engine, text string) string {
	t.Helper()
	engine.ReceiveMessage(p, &core.Message{SessionKey: "local-test:chat", Platform: p.Name(), UserID: "chat", Content: text, ReplyCtx: "ctx"})
	select {
	case result := <-p.replies:
		return result
	case <-time.After(15 * time.Second):
		t.Fatal("missing reply")
		return ""
	}
}

func TestSessionAgents_TOMLToCodexResume(t *testing.T) {
	dir := t.TempDir()
	extra, home := filepath.Join(dir, "other"), filepath.Join(dir, "codex-home")
	wd := filepath.Join(extra, "sub-project")
	for _, d := range []string{wd, filepath.Join(home, "sessions")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC_TEST_SESSION_RESUME", "yes")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude-home"))
	t.Setenv("CODEX_HOME", filepath.Join(dir, "not-the-configured-home"))
	project := fmt.Sprintf(`
[[projects]]
name = "example"
[projects.agent]
type = "claudecode"
[projects.agent.options]
work_dir = %q
cmd = [%q]
model = "primary-model"
mode = "bypassPermissions"
list_extra_dirs = [%q]
session_agents.codex = { cmd = [%q, "-test.run=^TestSessionAgentCLIHelper$", "--"], codex_home = %q, mode = "suggest", backend = "exec" }
[[projects.platforms]]
type = "local-test"
`, dir, exe, extra, exe, home)
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(project), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	proj := cfg.Projects[0]
	agent, err := core.CreateAgent(proj.Agent.Type, buildAgentOptions(dir, proj))
	if err != nil {
		t.Fatal(err)
	}
	p := &sessionAgentTestPlatform{replies: make(chan string, 10)}
	e := core.NewEngine("test", agent, []core.Platform{p}, "", core.LangEnglish)
	t.Cleanup(func() {
		if err := e.Stop(); err != nil {
			t.Error(err)
		}
	})
	if err := configureSessionAgents(e, dir, proj); err != nil {
		t.Fatal(err)
	}
	meta, err := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{"cwd": wd, "id": "thread-abc", "source": "cli"}})
	if err != nil {
		t.Fatal(err)
	}
	data := string(meta) + "\n" + `{"type":"response_item","payload":{"role":"user","content":[{"type":"input_text","text":"selected transcript"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(home, "sessions", "rollout-thread-abc.jsonl"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ command, want string }{
		{"/list -claude", "No sessions"},
		{"/list -codex", "selected transcript"},
		{"/switch 1", "[Codex]"},
		{"/history", "selected transcript"},
		{"return from selected thread", "adapter reached selected thread"},
	} {
		if reply := p.request(t, e, tc.command); !strings.Contains(reply, tc.want) {
			t.Fatalf("%s: %q, want %q", tc.command, reply, tc.want)
		}
	}
}

// Codex in a shared chat defaults to app-server (steer + fork); an explicit
// backend wins, and Claude options are never given a backend.
func TestSessionAgentOptions_CodexDefaultsToAppServer(t *testing.T) {
	proj := config.ProjectConfig{Name: "pc"}
	proj.Agent.Options = map[string]any{"list_extra_dirs": []any{"x"}}
	opts := sessionAgentOptions("codex", map[string]any{"mode": "suggest"}, "/w", "/d", proj)
	if opts["backend"] != "app_server" || opts["mode"] != "suggest" || opts["work_dir"] != "/w" {
		t.Fatalf("codex opts = %v, want backend=app_server mode kept", opts)
	}
	opts = sessionAgentOptions("codex", map[string]any{"backend": "exec"}, "/w", "/d", proj)
	if opts["backend"] != "exec" {
		t.Fatalf("explicit backend overridden: %v", opts["backend"])
	}
	opts = sessionAgentOptions("claudecode", map[string]any{"mode": "default"}, "/w", "/d", proj)
	if _, ok := opts["backend"]; ok {
		t.Fatal("claudecode must not get a backend option")
	}
}
