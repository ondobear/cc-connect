package core

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type listTestAgent struct {
	stubAgent
	name, label, dir string
	rows             []AgentSessionInfo
}

func (a *listTestAgent) Name() string           { return a.name }
func (a *listTestAgent) CLIBinaryName() string  { return strings.ToLower(a.label) }
func (a *listTestAgent) CLIDisplayName() string { return a.label }
func (a *listTestAgent) SetWorkDir(dir string)  { a.dir = dir }
func (a *listTestAgent) GetWorkDir() string     { return a.dir }
func (a *listTestAgent) ListSessions(context.Context) ([]AgentSessionInfo, error) {
	return a.rows, nil
}

func (a *listTestAgent) GetSessionHistory(_ context.Context, id string, _ int) ([]HistoryEntry, error) {
	return []HistoryEntry{{Role: "user", Content: "history of " + id}}, nil
}

type listTestSession struct {
	*cujAgentSession
	id string
}

func (s *listTestSession) CurrentSessionID() string { return s.id }

func (a *listTestAgent) StartSession(_ context.Context, id string) (AgentSession, error) {
	s := newCUJAgentSession()
	s.reply = fmt.Sprintf("resumed %s/%s in %s", a.label, id, a.dir)
	return &listTestSession{s, id}, nil
}

func newListTestEngine(t *testing.T, dir string, p Platform) (*Engine, *listTestAgent) {
	t.Helper()
	primary := &listTestAgent{name: "claudecode", label: "Claude", dir: dir,
		rows: []AgentSessionInfo{{ID: "primary-1", Summary: "primary conversation", MessageCount: 1}}}
	other := &listTestAgent{name: "codex", label: "Codex", dir: dir,
		rows: []AgentSessionInfo{{ID: "other-1", Summary: "secondary conversation", MessageCount: 1}}}
	e := NewEngine("test", primary, []Platform{p}, filepath.Join(dir, "primary.json"), LangEnglish)
	e.SetProjectStateStore(NewProjectStateStore(filepath.Join(dir, "state.json")))
	if err := e.AddSessionAgent(func() (Agent, error) {
		clone := *other
		return &clone, nil
	}, filepath.Join(dir, "other.json")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Stop(); err != nil {
			t.Error(err)
		}
	})
	return e, e.sessionAgents.sources["codex"].agent.(*listTestAgent)
}

func sendListCommand(t *testing.T, e *Engine, p *stubPlatformEngine, key, command string) string {
	t.Helper()
	p.clearSent()
	e.ReceiveMessage(p, &Message{SessionKey: key, Platform: p.Name(), UserID: key, Content: command, ReplyCtx: "ctx"})
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if sent := p.getSent(); len(sent) > 0 {
			return strings.Join(sent, "\n")
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no reply to %s", command)
	return ""
}

func TestSessionListArguments(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want listRequest
	}{
		{"", listRequest{"", 1}},
		{"3", listRequest{"", 3}},
		{"-CODEX", listRequest{"codex", 1}},
		{"-claude 2", listRequest{"claude", 2}},
		{"3 -codex", listRequest{"codex", 3}},
	} {
		got, ok := parseListRequest(strings.Fields(tc.raw))
		if !ok || got != tc.want {
			t.Errorf("%q: got %+v, %v", tc.raw, got, ok)
		}
	}
	for _, raw := range []string{"0", "-", "2 3", "-claude -codex", "-codex abc"} {
		if _, ok := parseListRequest(strings.Fields(raw)); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestSessionList_StableNumbersAndNoCrossAgentSideEffects(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e, other := newListTestEngine(t, t.TempDir(), p)
	key := "test:one"
	e.sessions.NewSession(key, "primary draft")
	cmd := func(raw string) string { return sendListCommand(t, e, p, key, raw) }
	if got := cmd("/list -codex"); !strings.Contains(got, "secondary conversation") || strings.Contains(got, "primary") || strings.Contains(got, "▶") {
		t.Fatalf("unexpected secondary list %q", got)
	}
	if got := cmd("/name 1 bad"); !strings.Contains(got, "another agent") {
		t.Fatalf("unsafe rename: %s", got)
	}
	if got := cmd("/delete 1"); !strings.Contains(got, "another agent") {
		t.Fatalf("unsafe delete: %s", got)
	}
	if got := cmd("/list -unknown"); !strings.Contains(got, "-claude") || !strings.Contains(got, "-codex") || strings.Contains(got, "conversation") {
		t.Fatalf("unexpected invalid selector reply: %s", got)
	}
	other.rows = append([]AgentSessionInfo{{ID: "newer", Summary: "newer conversation"}}, other.rows...)
	if got := cmd("/switch 1"); !strings.Contains(got, "[Codex] secondary conversation") {
		t.Fatalf("changed target after reorder: %s", got)
	}
	if got := cmd("/history"); !strings.Contains(got, "history of other-1") {
		t.Fatalf("missing history: %s", got)
	}
	if got := cmd("/list -claude"); !strings.Contains(got, "primary draft") || strings.Contains(got, "secondary") || strings.Contains(got, "▶") {
		t.Fatalf("wrong draft: %s", got)
	}
	if got := cmd("/switch -claude 2"); !strings.Contains(got, "primary draft") {
		t.Fatalf("local switch: %s", got)
	}
	if got := cmd("/list"); !strings.Contains(got, "primary conversation") || strings.Contains(got, "secondary") {
		t.Fatalf("wrong default after switching back: %s", got)
	}
}

func TestSessionList_StaleEntryCannotSelectAnotherTranscript(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e, other := newListTestEngine(t, t.TempDir(), p)
	cmd := func(raw string) string { return sendListCommand(t, e, p, "test:one", raw) }
	cmd("/list -codex")
	other.rows = []AgentSessionInfo{{ID: "replacement", Summary: "should not be selected"}}
	if got := cmd("/switch 1"); !strings.Contains(got, "No session matching") {
		t.Fatalf("stale switch: %s", got)
	}
	e.SetFilterExternalSessions(true)
	if got := cmd("/list -codex"); !strings.Contains(got, "Codex") || !strings.Contains(got, "No sessions") {
		t.Fatalf("filtered data visible: %s", got)
	}
	if got := cmd("/list"); !strings.Contains(got, "primary conversation") {
		t.Fatalf("changed primary context: %s", got)
	}
}

func TestSessionList_PageAndCardActionsRetainAgent(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e, other := newListTestEngine(t, t.TempDir(), p)
	const key = "test:user"
	for i := 2; i <= listPageSize+1; i++ {
		other.rows = append(other.rows, AgentSessionInfo{ID: fmt.Sprintf("other-%d", i), Summary: fmt.Sprintf("conversation %d", i)})
	}
	if got := sendListCommand(t, e, p, key, "/list -Codex 2"); !strings.Contains(got, "21.** conversation 21") || !strings.Contains(got, "/list -codex <page>") {
		t.Fatalf("paged reply: %s", got)
	}
	card := e.handleCardNav("nav:/list -codex", key)
	if _, ok := findCardAction(card, "nav:/list -codex 2"); !ok {
		t.Fatalf("missing next button: %+v", card)
	}
	next := e.handleCardNav("nav:/list -codex 2", key)
	if _, ok := findCardAction(next, "nav:/list -codex 1"); !ok {
		t.Fatal("missing previous button")
	}
	btn, ok := findCardAction(next, "act:/switch -codex other-21")
	if !ok {
		t.Fatalf("missing switch button: %+v", next)
	}
	e.handleCardNav("nav:/list -claude", key)
	after := e.handleCardNav(btn.Value, key)
	if after == nil || !strings.Contains(strings.ToLower(after.Header.Title), "codex") {
		t.Fatalf("did not switch from older card: %+v", after)
	}
	if got := sendListCommand(t, e, p, key, "/current"); !strings.Contains(got, "other-21") {
		t.Fatalf("wrong selection: %s", got)
	}
}

func TestSessionList_RestartKeepsAgentAndWorkDirPerChat(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	root, dir := t.TempDir(), t.TempDir()
	e, other := newListTestEngine(t, root, p)
	other.rows[0].WorkDir = dir
	if got := sendListCommand(t, e, p, "test:one", "/switch -codex 1"); !strings.Contains(got, "[Codex]") {
		t.Fatal(got)
	}
	if got := sendListCommand(t, e, p, "test:two", "/list"); !strings.Contains(got, "primary conversation") {
		t.Fatal(got)
	}
	reloaded, _ := newListTestEngine(t, root, p)
	a, sm := reloaded.chatContext("test:one")
	if a.Name() != "codex" || a.(WorkDirSwitcher).GetWorkDir() != dir || sm.GetOrCreateActive("test:one").GetAgentSessionID() != "other-1" {
		t.Fatalf("wrong restored source, directory or id: %s %s %s", a.Name(), a.(WorkDirSwitcher).GetWorkDir(), sm.GetOrCreateActive("test:one").GetAgentSessionID())
	}
	if a, sm := reloaded.chatContext("test:two"); a != reloaded.agent || sm != reloaded.sessions {
		t.Fatal("crossed chat boundary")
	}
	if reloaded.projectState.WorkDirOverride() != "" {
		t.Fatal("changed primary agent work_dir")
	}
}
