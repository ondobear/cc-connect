package claudecode

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestListSessions_BaseDirectoryRemainsAvailableAfterSwitch(t *testing.T) {
	config := t.TempDir()
	base, extra := t.TempDir(), t.TempDir()
	current := filepath.Join(extra, "project")
	for name, wd := range map[string]string{"root": base, "other": current, "excluded": filepath.Join(base, "private")} {
		p := filepath.Join(config, "projects", encodeClaudeProjectKey(wd))
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
		writeTranscript(t, filepath.Join(p, name+".jsonl"), []map[string]any{
			{"type": "user", "cwd": wd, "message": map[string]any{"content": name}},
		})
	}
	a := &Agent{workDir: current, configEnv: []string{"CLAUDE_CONFIG_DIR=" + config}, listBaseDir: base, listExtraDirs: []string{extra}}
	rows, err := a.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, s := range rows {
		seen[s.ID] = s.WorkDir
	}
	if len(rows) != 2 || seen["root"] != base || seen["other"] != "" || rows[0].ID == "excluded" || rows[1].ID == "excluded" {
		t.Fatalf("wrong root scope or duplicates: %+v", rows)
	}
}
