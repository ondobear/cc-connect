package feishu

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/chenhg5/cc-connect/core"
)

// Reuse the rich-card tool descriptions, but never put command arguments,
// local paths or tool output in the quiet card.
func (p *Platform) PreviewToolLabel(name, input string) core.MsgKey {
	if name == "MCP" {
		name, _, _ = strings.Cut(input, "\n")
		input = ""
	}
	switch buildToolDisplay(name, input).Title {
	case "Read", "Inspect files", "Load skill", "Skill Read":
		return core.MsgPreviewFiles
	case "Search files", "Search text":
		return core.MsgPreviewSearch
	case "Search web", "Fetch web page", "Browser":
		return core.MsgPreviewWeb
	case "Edit":
		return core.MsgPreviewEdit
	case "Run command", "Command I/O":
		return core.MsgPreviewRun
	default:
		return core.MsgPreviewTool
	}
}

// Coalesce adjacent calls with the same outcome, keeping the real tool
// counters in the panel title. A finished answer has no running indicator.
func activityPanel(view core.TurnPreview, active bool) map[string]any {
	if len(view.Activities) == 0 {
		return map[string]any{
			"tag": "markdown", "text_size": "notation", "content": view.Elapsed,
			"icon": map[string]any{"tag": "standard_icon", "token": "alarm-clock_outlined", "color": "blue"},
		}
	}
	var rows []string
	for start := 0; start < len(view.Activities); {
		step := view.Activities[start]
		icon := "·"
		switch {
		case step.Failed:
			icon = "<font color='orange'>!</font>"
		case step.Done:
			icon = "<font color='green'>✓</font>"
		case active:
			icon = "<font color='blue'>●</font>"
		}
		end := start + 1
		for end < len(view.Activities) {
			next := view.Activities[end]
			if next.Label != step.Label || next.Done != step.Done || next.Failed != step.Failed {
				break
			}
			end++
		}
		row := icon + "  " + step.Label
		if end-start > 1 {
			row += fmt.Sprintf(" × %d", end-start)
		}
		rows = append(rows, row)
		start = end
	}
	panel := buildRichPanel(view.ActivityTitle+" · "+view.Elapsed, []map[string]any{cardTableCellMarkdown(strings.Join(rows, "\n"), "")})
	panel["expanded"] = active
	return panel
}

func (p *Platform) BuildTurnPreview(view core.TurnPreview) string {
	if !p.useInteractiveCard {
		return ""
	}
	title, done, total := view.Title, view.Done, view.Total
	label := title
	if total > 0 {
		label += fmt.Sprintf("　%d / %d　%d%%", done, total, 100*done/total)
	}
	var elements []map[string]any
	if action := cardPlainText(view.Action); action != "" && action != title {
		elements = append(elements, map[string]any{
			"tag": "div", "text": map[string]any{"tag": "plain_text", "content": action},
		})
	}
	if total > 0 {
		elements = append(elements, map[string]any{
			"tag": "chart", "height": "12px",
			"chart_spec": map[string]any{
				"type": "linearProgress", "direction": "horizontal", "padding": 0,
				"data":   map[string]any{"values": []map[string]any{{"type": title, "value": float64(done) / float64(total)}}},
				"xField": "value", "yField": "type", "seriesField": "type",
				"axes": []map[string]any{{"orient": "bottom", "visible": false, "min": 0, "max": 1}, {"orient": "left", "visible": false}},
			},
		})
	}
	elements = append(elements, activityPanel(view, true))
	return progressElementJSON(map[string]any{
		"schema": "2.0", "config": map[string]any{"width_mode": "fill"},
		"header": map[string]any{"template": "blue", "title": map[string]any{"tag": "plain_text", "content": label}},
		"body":   map[string]any{"elements": elements},
	})
}

var (
	answerTitle   = regexp.MustCompile(`^#{1,3} +(.+)$`)
	answerHeading = regexp.MustCompile(`^(?:#{1,6} +(.+)|\*\*([^*]{1,36})\*\*)$`)
	answerAmount  = regexp.MustCompile(`^[-*] ([^:：*|=＝]{1,28})[:：] *(\*\*[+−-]?[¥￥$]?[0-9][0-9,.]* *(?:元|%)?\*\*)$`)
	// Match a whole arithmetic line, never split an equation into amount rows.
	answerEquation = regexp.MustCompile(`(?m)^[¥￥$0-9（(][0-9.,元% ¥￥$()（）]*[+−×÷/\-][0-9.,元% ¥￥$()（）+−×÷/\-]+[=＝] *[+−-]?[¥￥$]?[0-9][0-9,.]* *(?:元|%)?$`)
)

func answerRow(label, amount string) map[string]any {
	return map[string]any{
		"tag": "column_set", "flex_mode": "none",
		"columns": []map[string]any{
			{"tag": "column", "width": "weighted", "weight": 1, "elements": []map[string]any{cardTableCellMarkdown(label, "")}},
			{"tag": "column", "width": "auto", "elements": []map[string]any{cardTableCellMarkdown(amount, "right")}},
		},
	}
}

func answerElements(body []map[string]any) []map[string]any {
	var elements []map[string]any
	for _, element := range body {
		text, _ := element["content"].(string)
		if element["tag"] != "markdown" || strings.Contains(text, "```") || strings.Contains(text, "|") {
			elements = append(elements, element)
			continue
		}
		var lines []string
		flush := func() {
			if block := strings.Trim(strings.Join(lines, "\n"), "\n"); strings.TrimSpace(block) != "" {
				elements = append(elements, cardTableCellMarkdown(block, ""))
			}
			lines = nil
		}
		for _, line := range strings.Split(text, "\n") {
			if heading := answerHeading.FindStringSubmatch(line); heading != nil {
				flush()
				elements = append(elements, map[string]any{"tag": "markdown", "text_size": "heading-3", "content": heading[1] + heading[2]})
			} else if answerEquation.MatchString(line) {
				flush()
				elements = append(elements, cardTableCellMarkdown("**"+line+"**", ""))
			} else if pair := answerAmount.FindStringSubmatch(line); pair != nil {
				flush()
				elements = append(elements, answerRow(pair[1], pair[2]))
			} else {
				if strings.HasPrefix(line, "✓ ") {
					line = "<font color='green'>✓</font> " + strings.TrimPrefix(line, "✓ ")
				} else if strings.HasPrefix(line, "⚠ ") {
					line = "<font color='orange'>⚠</font> " + strings.TrimPrefix(line, "⚠ ")
				}
				lines = append(lines, line)
			}
		}
		flush()
	}
	if len(elements) == 0 || len(elements)*5 > cardTableMaxComponents {
		return body
	}
	return elements
}

func answerCardJSON(content, footer string) string {
	return renderAnswerCard(content, footer, nil)
}

func (p *Platform) BuildTurnAnswer(text, footer string, view core.TurnPreview) string {
	return renderAnswerCard(text, footer, activityPanel(view, false))
}

func renderAnswerCard(content, footer string, activity map[string]any) string {
	first, rest, multiline := strings.Cut(strings.TrimLeft(content, "\r\n"), "\n")
	var title string
	if match := answerTitle.FindStringSubmatch(strings.TrimSpace(first)); match != nil {
		title = strings.TrimSpace(match[1])
	}
	card := map[string]any{"schema": "2.0", "config": map[string]any{"width_mode": "fill"}}
	if multiline && title != "" && utf8.RuneCountInString(title) <= 48 && strings.TrimSpace(rest) != "" && !strings.ContainsAny(title, "`*[]<>") {
		template := "blue"
		if strings.HasPrefix(title, "⚠") {
			template = "orange"
		} else if activity != nil {
			template = "green"
		}
		card["header"] = map[string]any{"template": template, "title": map[string]any{"tag": "plain_text", "content": title}}
		content = strings.TrimLeft(rest, "\r\n")
	}
	content = prepareCardMarkdown(content)
	body := answerElements(buildCardBodyElements(content))
	marshal := func(elements []map[string]any) string {
		if strings.TrimSpace(footer) != "" {
			elements = append(elements, map[string]any{"tag": "hr"}, map[string]any{
				"tag": "markdown", "text_size": "notation", "content": sanitizeCardMarkdownForCard(footer),
			})
		}
		card["body"] = map[string]any{"elements": elements}
		encoded, _ := json.Marshal(card)
		return string(encoded)
	}
	if activity != nil && len(body)*5+2 <= cardTableMaxComponents {
		if withActivity := marshal(append(body, activity)); len(withActivity) <= maxRichCardJSONBytes {
			return withActivity
		}
	}
	encoded := marshal(body)
	if len(encoded) > maxRichCardJSONBytes && (len(body) != 1 || body[0]["tag"] != "markdown") {
		return marshal([]map[string]any{cardTableCellMarkdown(sanitizeCardMarkdownForCard(content), "")})
	}
	return encoded
}
