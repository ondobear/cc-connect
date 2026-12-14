package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTranscript writes one JSON object per line, mirroring Claude Code's
// session transcript format.
func writeTranscript(t *testing.T, path string, entries []map[string]any) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create transcript: %v", err)
	}
	defer f.Close()
	for _, e := range entries {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatalf("marshal entry: %v", err)
		}
		if _, err := f.Write(append(b, '\n')); err != nil {
			t.Fatalf("write entry: %v", err)
		}
	}
}

func findSession(t *testing.T, sessions []struct{ ID string }, id string) bool { return false }

func TestListSessionsIncludesExtraDirs(t *testing.T) {
	root := t.TempDir()
	configHome := filepath.Join(root, "claude")
	projectsBase := filepath.Join(configHome, "projects")
	workDir := filepath.Join(root, "work")
	extraDir := filepath.Join(root, "aivideo")
	subDir := filepath.Join(extraDir, "项目", "第2段")
	for _, d := range []string{workDir, subDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	// Session owned by the agent's own work_dir.
	ownDir := filepath.Join(projectsBase, encodeClaudeProjectKey(workDir))
	if err := os.MkdirAll(ownDir, 0o755); err != nil {
		t.Fatalf("mkdir own project dir: %v", err)
	}
	writeTranscript(t, filepath.Join(ownDir, "own-session.jsonl"), []map[string]any{
		{"type": "user", "message": map[string]any{"content": "home session"}},
	})

	// Session belonging to a subdirectory of an extra dir. The project dir
	// name is the encoded subpath, which the extra-dir scan must match.
	extraProjectDir := filepath.Join(projectsBase, encodeClaudeProjectKey(subDir))
	if err := os.MkdirAll(extraProjectDir, 0o755); err != nil {
		t.Fatalf("mkdir extra project dir: %v", err)
	}
	writeTranscript(t, filepath.Join(extraProjectDir, "extra-session.jsonl"), []map[string]any{
		{"type": "user", "cwd": subDir, "message": map[string]any{"content": "记录一下"}},
		{"type": "ai-title", "aiTitle": "AIVideo 会话"},
	})

	a := &Agent{
		workDir:       workDir,
		configEnv:     []string{"CLAUDE_CONFIG_DIR=" + configHome},
		listExtraDirs: []string{extraDir},
	}
	got, err := a.ListSessions(context.Background())
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}

	byID := map[string]int{}
	for i, s := range got {
		byID[s.ID] = i
	}
	if _, ok := byID["own-session"]; !ok {
		t.Fatalf("own work_dir session missing from list: %+v", got)
	}
	idx, ok := byID["extra-session"]
	if !ok {
		t.Fatalf("extra-dir session missing from list: %+v", got)
	}
	extra := got[idx]
	if extra.Summary != "AIVideo 会话" {
		t.Errorf("extra session summary = %q, want %q", extra.Summary, "AIVideo 会话")
	}
	if !samePath(extra.WorkDir, subDir) {
		t.Errorf("extra session WorkDir = %q, want %q", extra.WorkDir, subDir)
	}
	if got[0].ID != "extra-session" && got[1].ID != "extra-session" {
		t.Errorf("extra session not sorted by mtime: %+v", got)
	}

	// Sessions from the agent's own work_dir carry no WorkDir override, so
	// the list stays unchanged for users who don't configure extra dirs.
	for _, s := range got {
		if s.ID == "own-session" && s.WorkDir != "" {
			t.Errorf("own work_dir session WorkDir = %q, want empty", s.WorkDir)
		}
	}
}

func TestListSessionsExtraDirsFallBackToRoot(t *testing.T) {
	root := t.TempDir()
	configHome := filepath.Join(root, "claude")
	projectsBase := filepath.Join(configHome, "projects")
	workDir := filepath.Join(root, "work")
	extraDir := filepath.Join(root, "aivideo")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("mkdir work: %v", err)
	}
	if err := os.MkdirAll(extraDir, 0o755); err != nil {
		t.Fatalf("mkdir extra: %v", err)
	}

	// The transcript records a cwd from before the project was moved, so it
	// no longer exists. The session should still be listed and its WorkDir
	// should fall back to the configured extra dir.
	extraProjectDir := filepath.Join(projectsBase, encodeClaudeProjectKey(extraDir))
	if err := os.MkdirAll(extraProjectDir, 0o755); err != nil {
		t.Fatalf("mkdir extra project dir: %v", err)
	}
	staleCwd := filepath.Join(root, "old-name-that-was-renamed")
	writeTranscript(t, filepath.Join(extraProjectDir, "moved.jsonl"), []map[string]any{
		{"type": "user", "cwd": staleCwd, "message": map[string]any{"content": "old cwd"}},
	})

	a := &Agent{
		workDir:       workDir,
		configEnv:     []string{"CLAUDE_CONFIG_DIR=" + configHome},
		listExtraDirs: []string{extraDir},
	}
	got, err := a.ListSessions(context.Background())
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	var found bool
	for _, s := range got {
		if s.ID == "moved" {
			found = true
			if !samePath(s.WorkDir, extraDir) {
				t.Errorf("WorkDir = %q, want fallback %q", s.WorkDir, extraDir)
			}
		}
	}
	if !found {
		t.Fatalf("moved session missing from list: %+v", got)
	}
}

func TestListSessionsNoExtraDirsKeepsOldBehavior(t *testing.T) {
	root := t.TempDir()
	configHome := filepath.Join(root, "claude")
	projectsBase := filepath.Join(configHome, "projects")
	workDir := filepath.Join(root, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("mkdir work: %v", err)
	}
	ownDir := filepath.Join(projectsBase, encodeClaudeProjectKey(workDir))
	if err := os.MkdirAll(ownDir, 0o755); err != nil {
		t.Fatalf("mkdir own project dir: %v", err)
	}
	writeTranscript(t, filepath.Join(ownDir, "only.jsonl"), []map[string]any{
		{"type": "user", "message": map[string]any{"content": "only one"}},
	})

	a := &Agent{workDir: workDir, configEnv: []string{"CLAUDE_CONFIG_DIR=" + configHome}}
	got, err := a.ListSessions(context.Background())
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(got) != 1 || got[0].ID != "only" {
		t.Fatalf("got %+v, want the single own session", got)
	}
}

func TestScanSessionMetaLiteTailMessageCount(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.jsonl")

	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Push the file past the head window so the tail scan runs.
	if _, err := f.WriteString(strings.Repeat("padding-not-json", extraDirHeadBytes/16) + "\n"); err != nil {
		t.Fatalf("pad: %v", err)
	}
	entry := map[string]any{"type": "system", "subtype": "turn_duration", "messageCount": 1445}
	b, _ := json.Marshal(entry)
	if _, err := f.Write(append(b, '\n')); err != nil {
		t.Fatalf("write tail: %v", err)
	}
	f.Close()

	_, count, _ := scanSessionMetaLite(path)
	if count != 1445 {
		t.Errorf("count = %d, want 1445 from tail messageCount", count)
	}
}

func TestPathUnderAny(t *testing.T) {
	root := t.TempDir()
	extra := filepath.Join(root, "aivideo")
	inside := filepath.Join(extra, "项目", "第2段")
	outside := filepath.Join(root, "other")

	if !pathUnderAny(extra, []string{extra}) {
		t.Errorf("exact dir should match")
	}
	if !pathUnderAny(inside, []string{extra}) {
		t.Errorf("subdir should match")
	}
	if pathUnderAny(outside, []string{extra}) {
		t.Errorf("sibling dir should not match")
	}
	if pathUnderAny(extra+"2", []string{extra}) {
		t.Errorf("prefix-only sibling should not match")
	}
}
