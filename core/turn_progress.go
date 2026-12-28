package core

import (
	"strings"
	"time"
)

const turnProgressInterval = 2 * time.Minute

type WorkProgress struct {
	Label  MsgKey
	ItemID string
	Done   int
	Total  int
}

type TurnPreviewRenderer interface {
	BuildTurnPreview(title, elapsed string, done, total int) string
}

// One bounded window per interactive turn. Never store tool inputs, tool
// output, or unmarked thinking events. Only acknowledge successful sends.
type turnProgress struct {
	notes               []string
	calls, results      int
	batch, steps        *WorkProgress
	captured, delivered int
}

func (d *turnProgress) updateWork(work *WorkProgress) {
	if work == nil || work.Done < 0 || work.Done > work.Total {
		return
	}
	if work.Label == MsgPreviewSteps {
		d.steps = nil
		if work.Total > 1 && work.Done < work.Total {
			d.steps = work
		}
	} else if work.Total > 0 && work.Done < work.Total {
		d.batch = work
	} else if d.batch != nil && d.batch.ItemID == work.ItemID {
		d.batch = nil
	}
}

func (d *turnProgress) preview(renderer TurnPreviewRenderer, language *I18n, elapsed time.Duration) string {
	label := MsgPreviewAnalyze
	if d.calls > d.results {
		label = MsgPreviewRead
	} else if d.calls > 0 {
		label = MsgPreviewReview
	}
	work := d.batch
	if work == nil {
		work = d.steps
	}
	done, total := 0, 0
	if work != nil {
		label, done, total = work.Label, work.Done, work.Total
	}
	duration := strings.TrimPrefix(formatElapsed(elapsed.Truncate(time.Second), false, language.CurrentLang()), "⏱ ")
	return renderer.BuildTurnPreview(language.T(label), strings.Replace(duration, ".0", "", 1), done, total)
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
