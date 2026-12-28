package feishu

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

func (p *Platform) BuildTurnPreview(title, elapsed string, done, total int) string {
	if !p.useInteractiveCard {
		return ""
	}
	label := "**" + title + "**"
	if total > 0 {
		label += fmt.Sprintf("　%d / %d　**%d%%**", done, total, 100*done/total)
	}
	elements := []map[string]any{cardTableCellMarkdown(label, "")}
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
	elements = append(elements, map[string]any{
		"tag": "markdown", "text_size": "notation", "content": elapsed,
		"icon": map[string]any{"tag": "standard_icon", "token": "alarm-clock_outlined", "color": "blue"},
	})
	return progressElementJSON(map[string]any{
		"schema": "2.0", "config": map[string]any{"width_mode": "fill"},
		"body": map[string]any{"elements": elements},
	})
}

var answerAmount = regexp.MustCompile(`^- ([^:：*|=＝]{1,28})[:：] *(\*\*[+−-]?[¥￥$]?[0-9][0-9,.]* *(?:元|%)?\*\*)$`)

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
			if heading, ok := strings.CutPrefix(line, "##### "); ok && strings.TrimSpace(heading) != "" {
				flush()
				elements = append(elements, map[string]any{"tag": "markdown", "text_size": "heading-3", "content": heading})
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
	first, rest, multiline := strings.Cut(content, "\n")
	title, titled := strings.CutPrefix(first, "## ")
	title = strings.TrimSpace(title)
	card := map[string]any{"schema": "2.0", "config": map[string]any{"width_mode": "fill"}}
	if titled && multiline && title != "" && utf8.RuneCountInString(title) <= 48 && strings.TrimSpace(rest) != "" && !strings.ContainsAny(title, "`*[]<>") {
		template := "blue"
		if strings.HasPrefix(title, "⚠") {
			template = "orange"
		}
		card["header"] = map[string]any{"template": template, "title": map[string]any{"tag": "plain_text", "content": title}}
		content = strings.TrimLeft(rest, "\r\n")
	}
	content = prepareCardMarkdown(content)
	body := buildCardBodyElements(content)
	if card["header"] != nil {
		body = answerElements(body)
	}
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
	encoded := marshal(body)
	if len(encoded) > maxRichCardJSONBytes && (len(body) != 1 || body[0]["tag"] != "markdown") {
		return marshal([]map[string]any{cardTableCellMarkdown(sanitizeCardMarkdownForCard(content), "")})
	}
	return encoded
}
