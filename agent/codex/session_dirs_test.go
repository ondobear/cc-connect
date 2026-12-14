package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/agent/internal/sessiondirs"
)

func TestAgentListSessions_ExtraDirsAndReadOnlyMetadata(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "home")
	extra := filepath.Join(root, "extra")
	current := filepath.Join(extra, "项目")
	dir := filepath.Join(root, "codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var fromExec []byte
	for id, wd := range map[string]string{
		"work": current, "base": base, "top": extra, "nested": filepath.Join(extra, "child"),
		"excluded": extra + "-backup", "private": filepath.Join(base, "private"), "missing": "",
	} {
		payload, err := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{
			"id": id, "cwd": wd, "source": "exec", "originator": "codex_exec",
		}})
		if err != nil {
			t.Fatal(err)
		}
		payload = append(payload, '\n')
		if id == "top" {
			fromExec = payload
		}
		f := filepath.Join(dir, "rollout-"+id+".jsonl")
		if err := os.WriteFile(f, payload, 0600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(1710000000, 0)
		if err := os.Chtimes(f, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	a := &Agent{workDir: current, listBaseDir: base, listExtraDirs: sessiondirs.Extra([]any{extra, "", 42}), codexHome: filepath.Dir(dir)}
	got, err := a.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ id, wd string }{{"base", base}, {"nested", filepath.Join(extra, "child")}, {"top", extra}, {"work", ""}}
	if len(got) != len(want) {
		t.Fatalf("unexpected scope: %+v", got)
	}
	for i, entry := range want {
		if got[i].ID != entry.id || got[i].WorkDir != entry.wd {
			t.Errorf("row %d: got %+v want %+v", i, got[i], entry)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "rollout-top.jsonl"))
	if err != nil || string(data) != string(fromExec) {
		t.Fatalf("listing rewrote the transcript: %s (%v)", data, err)
	}
}
