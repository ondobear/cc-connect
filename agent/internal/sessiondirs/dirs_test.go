package sessiondirs

import (
	"path/filepath"
	"testing"
)

func TestUnderAny(t *testing.T) {
	root := t.TempDir()
	extra := filepath.Join(root, "aivideo")
	inside := filepath.Join(extra, "项目", "第2段")
	outside := filepath.Join(root, "other")

	if !UnderAny(extra, []string{extra}) {
		t.Errorf("exact dir should match")
	}
	if !UnderAny(inside, []string{extra}) {
		t.Errorf("subdir should match")
	}
	if UnderAny(outside, []string{extra}) {
		t.Errorf("sibling dir should not match")
	}
	if UnderAny(extra+"2", []string{extra}) {
		t.Errorf("prefix-only sibling should not match")
	}
}
