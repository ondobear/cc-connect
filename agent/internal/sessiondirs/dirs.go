// Package sessiondirs resolves the directories shared by local transcript readers.
package sessiondirs

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Extra accepts both TOML arrays and values passed directly by the engine.
func Extra(value any) []string {
	var dirs []string
	add := func(raw string) {
		dir := strings.TrimSpace(raw)
		if dir == "" {
			return
		}
		if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, "~\\") {
			if home, err := os.UserHomeDir(); err == nil {
				dir = filepath.Join(home, dir[1:])
			}
		}
		if abs, err := filepath.Abs(dir); err == nil {
			dirs = append(dirs, abs)
		}
	}
	switch v := value.(type) {
	case string:
		add(v)
	case []string:
		for _, dir := range v {
			add(dir)
		}
	case []any:
		for _, item := range v {
			if dir, ok := item.(string); ok {
				add(dir)
			}
		}
	}
	return dirs
}

func Equal(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// UnderAny includes roots themselves, but excludes similarly named siblings.
func UnderAny(path string, roots []string) bool {
	for _, root := range roots {
		rel, err := filepath.Rel(root, path)
		if err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return true
		}
	}
	return false
}
