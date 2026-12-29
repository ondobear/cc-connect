package core

import (
	"strings"
	"time"
)

const turnProgressInterval = 2 * time.Minute

type WorkProgress struct {
	Label  MsgKey
	ItemID string
	Step   string // Public title of the current plan step, when supplied by the agent.
	Done   int
	Total  int
}

// TurnPreview contains only user-facing progress. Tool arguments and results
// never enter the timeline, even when a command runs for several minutes.
type TurnPreview struct {
	Title, Action, Elapsed string
	Done, Total            int
	ActivityTitle          string
	Activities             []TurnActivity
}

type TurnActivity struct {
	itemID string // Correlates parallel calls, including calls of the same tool.
	Label  string
	Done   bool
	Failed bool
}

type TurnPreviewRenderer interface {
	PreviewToolLabel(name, input string) MsgKey
	BuildTurnPreview(view TurnPreview) string
	BuildTurnAnswer(text, footer string, view TurnPreview) string
}

// One bounded window per interactive turn. Never store tool inputs, tool
// output, or unmarked thinking events. Only acknowledge successful sends.
type turnProgress struct {
	notes               []string
	activities          []TurnActivity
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
		if work.Done < work.Total {
			d.steps = work
		}
	} else if work.Total > 0 && work.Done < work.Total {
		d.batch = work
	} else if d.batch != nil && d.batch.ItemID == work.ItemID {
		d.batch = nil
	}
}

// Keep the visible tail small. An out-of-order result for an evicted call
// must not mark a newer call as complete.
func (d *turnProgress) startTool(event Event, label string) {
	step := TurnActivity{Label: label}
	if event.Progress != nil {
		step.itemID = event.Progress.ItemID
	}
	const maxActivities = 5
	if len(d.activities) == maxActivities {
		d.activities = d.activities[1:]
	}
	d.activities = append(d.activities, step)
}

func (d *turnProgress) finishTool(event Event) {
	var id string
	if event.Progress != nil {
		id = event.Progress.ItemID
	}
	for i := range d.activities {
		step := &d.activities[i]
		if step.Done || step.itemID != id {
			continue
		}
		step.Done = true
		step.Failed = event.ToolSuccess != nil && !*event.ToolSuccess || event.ToolStatus == "failed" || event.ToolStatus == "error"
		return
	}
}

func (d *turnProgress) preview(renderer TurnPreviewRenderer, language *I18n, elapsed time.Duration) string {
	return renderer.BuildTurnPreview(d.view(language, elapsed))
}

func (d *turnProgress) view(language *I18n, elapsed time.Duration) TurnPreview {
	label := MsgPreviewAnalyze
	if d.calls > d.results {
		label = MsgPreviewRead
	} else if d.calls > 0 {
		label = MsgPreviewReview
	}
	view := TurnPreview{Title: language.T(label), Activities: d.activities}
	if len(d.notes) > 0 {
		view.Action = d.notes[len(d.notes)-1]
	}
	if d.steps != nil && d.steps.Step != "" {
		view.Action = d.steps.Step
	}
	work := d.batch
	if work == nil && d.steps != nil && d.steps.Total > 1 {
		work = d.steps
	}
	if work != nil {
		view.Title, view.Done, view.Total = language.T(work.Label), work.Done, work.Total
	}
	if view.Action == "" && d.calls > d.results && work == nil {
		for index := len(d.activities) - 1; index >= 0; index-- {
			if !d.activities[index].Done {
				view.Title = d.activities[index].Label
				break
			}
		}
	}
	if len(d.activities) > 0 {
		view.ActivityTitle = language.Tf(MsgPreviewActivity, d.calls, d.results)
	}
	duration := strings.TrimPrefix(formatElapsed(elapsed.Truncate(time.Second), false, language.CurrentLang()), "⏱ ")
	view.Elapsed = strings.Replace(duration, ".0", "", 1)
	return view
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
