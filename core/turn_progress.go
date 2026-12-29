package core

import (
	"strings"
	"time"
)

const turnProgressInterval = 2 * time.Minute

// One bounded window per interactive turn. Never store tool inputs, tool
// output, or unmarked thinking events. Only acknowledge successful sends.
type turnProgress struct {
	notes               []string
	calls, results      int
	captured, delivered int
}

func (d *turnProgress) add(text string) {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" || isEllipsisOnly(text) || isSilentReply(text) {
		return
	}
	text = truncateIf(text, 170)
	for _, note := range d.notes {
		if note == text {
			return
		}
	}
	if len(d.notes) == 5 {
		d.notes = d.notes[1:]
	}
	d.notes = append(d.notes, text)
}

func (d *turnProgress) capture(parts []string, start int) {
	start = max(start, d.captured)
	if start < len(parts) {
		d.add(strings.Join(parts[start:], ""))
		d.captured = len(parts)
	}
}

func (d *turnProgress) summary(e *Engine, elapsed time.Duration) string {
	lines := []string{e.i18n.Tf(MsgTurnStillRunning, int(elapsed.Minutes()))}
	for _, note := range d.notes {
		lines = append(lines, "• "+note)
	}
	if d.calls+d.results > 0 {
		lines = append(lines, e.i18n.Tf(MsgTurnActivity, d.calls, d.results))
	}
	return strings.Join(lines, "\n")
}

func (d *turnProgress) sent() {
	*d = turnProgress{captured: d.captured, delivered: d.captured}
}
