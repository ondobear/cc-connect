package claudecode

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoredContextUsage_PreResume(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "work")
	project := filepath.Join(home, "projects", encodeClaudeProjectKey(work))
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	const records = `{"type":"assistant","message":{"usage":{"input_tokens":45}}}
{"type":"assistant","message":{"usage":{"input_tokens":2,"cache_read_input_tokens":228203,"cache_creation_input_tokens":686}}}
{"type":"system","subtype":"turn_duration"}
`
	for _, rel := range []string{"legacy.jsonl", "../outside.jsonl"} {
		if err := os.WriteFile(filepath.Join(project, rel), []byte(records), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := &Agent{workDir: work, configEnv: []string{"CLAUDE_CONFIG_DIR=" + home}}
	if got := a.StoredContextUsage("legacy"); got == nil || got.UsedTokens != 228891 {
		t.Fatalf("bad prompt size, got %+v", got)
	}
	for _, id := range []string{"", "missing", "../outside", "./legacy"} {
		if got := a.StoredContextUsage(id); got != nil {
			t.Fatalf("unexpected usage for %q: %+v", id, got)
		}
	}
}
