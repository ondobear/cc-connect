// Package sessionlist holds the ordering and display rules shared by the local
// transcript readers (Claude Code, Codex). Format-specific parsing stays in
// each agent package; only the rules that must behave identically across
// agents live here, so a new agent gets them without copying code.
package sessionlist

import (
	"sort"

	"github.com/chenhg5/cc-connect/core"
)

// Sort orders sessions newest first, with the ID as a stable tiebreak so two
// scans of the same transcript set always render in the same order.
func Sort(rows []core.AgentSessionInfo) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ModifiedAt.Equal(rows[j].ModifiedAt) {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].ModifiedAt.After(rows[j].ModifiedAt)
	})
}

// Clip shortens s to at most n runes. It works on runes rather than bytes so a
// CJK title is never cut mid-character, and it reports whether it cut anything
// so callers can skip the suffix for a title that already fits.
func Clip(s string, n int) (string, bool) {
	if n <= 0 {
		return "", s != ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s, false
	}
	return string(runes[:n]) + "...", true
}
