package core

import (
	"os"
	"path/filepath"
	"testing"
)

// wdAgent is a minimal WorkDirSwitcher for tests. The embedded Agent interface
// satisfies the rest of the contract without implementing it.
type wdAgent struct {
	Agent
	dir string
}

func (a *wdAgent) SetWorkDir(dir string) { a.dir = dir }
func (a *wdAgent) GetWorkDir() string    { return a.dir }

func TestSessionWorkDirTag(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "current")
	other := filepath.Join(root, "aivideo", "项目名")
	for _, d := range []string{current, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}

	a := &wdAgent{dir: current}
	e := &Engine{}

	if tag := e.sessionWorkDirTag(a, AgentSessionInfo{WorkDir: ""}); tag != "" {
		t.Errorf("empty WorkDir should have no tag, got %q", tag)
	}
	if tag := e.sessionWorkDirTag(a, AgentSessionInfo{WorkDir: current}); tag != "" {
		t.Errorf("same work_dir should have no tag, got %q", tag)
	}
	tag := e.sessionWorkDirTag(a, AgentSessionInfo{WorkDir: other})
	want := "📁项目名 "
	if tag != want {
		t.Errorf("tag = %q, want %q", tag, want)
	}
}

func TestApplySessionWorkDir(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "current")
	target := filepath.Join(root, "target")
	for _, d := range []string{current, target} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}

	a := &wdAgent{dir: current}
	e := &Engine{}
	e.applySessionWorkDir(a, target)
	if a.dir != target {
		t.Fatalf("work_dir = %q, want %q", a.dir, target)
	}

	// Missing directories must not move the agent.
	target2 := filepath.Join(root, "missing")
	e.applySessionWorkDir(a, target2)
	if a.dir != target {
		t.Errorf("work_dir moved to a missing dir: %q", a.dir)
	}

	// Multi-workspace mode assigns a directory per workspace and must leave
	// the agent alone.
	e.multiWorkspace = true
	e.applySessionWorkDir(a, current)
	if a.dir != target {
		t.Errorf("multi-workspace mode should not switch dir, got %q", a.dir)
	}
}
