package core

import (
	"fmt"
	"strings"
)

type sessionListRow struct {
	number   int
	id, text string
	active   bool
}

type sessionListPage struct {
	request      listRequest
	name         string
	total, pages int
	rows         []sessionListRow
}

func (e *Engine) sessionList(current sessionBackend, key string, request listRequest) (sessionListPage, error) {
	target, err := e.sessionSourceFor(current, request.name)
	if err != nil {
		return sessionListPage{}, err
	}
	rows, err := e.listCommandSessions(target.agent, target.sessions, key)
	if err != nil {
		return sessionListPage{}, fmt.Errorf(e.i18n.T(MsgListError), err)
	}
	e.rememberList(key, target, rows)
	total := len(rows)
	pages := max(1, (total+listPageSize-1)/listPageSize)
	request.page = min(max(1, request.page), pages)
	page := sessionListPage{request: request, name: target.agent.Name(), total: total, pages: pages}
	if request.name != "" {
		page.name = sessionAgentLabel(target.agent)
	}
	var activeID, localID string
	if current.sessions == target.sessions && total > 0 && current.sessions.ActiveSessionID(key) != "" {
		s := current.sessions.GetOrCreateActive(key)
		activeID, localID = s.GetAgentSessionID(), localSessionPrefix+s.ID
	}
	start := (request.page - 1) * listPageSize
	for i := start; i < min(start+listPageSize, total); i++ {
		s := rows[i]
		active := s.ID != "" && (s.ID == activeID || s.ID == localID)
		marker := "◻"
		if active {
			marker = "▶"
		}
		name := target.sessions.GetSessionName(s.ID)
		if name == "" {
			name = strings.Join(strings.Fields(s.Summary), " ")
			if name == "" {
				name = e.i18n.T(MsgListEmptySummary)
			}
			if runes := []rune(name); len(runes) > 40 {
				name = string(runes[:40]) + "…"
			}
		} else {
			name = "📌 " + name
		}
		name = e.sessionWorkDirTag(target.agent, s) + name
		line := e.i18n.Tf(MsgListItem, marker, i+1, name, s.MessageCount, s.ModifiedAt.Format("01-02 15:04"))
		page.rows = append(page.rows, sessionListRow{number: i + 1, id: s.ID, text: line, active: active})
	}
	return page, nil
}

func (e *Engine) cmdList(p Platform, msg *Message, args []string) {
	request, ok := parseListRequest(args)
	if !ok {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgListUsage))
		return
	}
	agent, sessions, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	page, err := e.sessionList(sessionBackend{agent, sessions}, msg.SessionKey, request)
	if err != nil {
		e.reply(p, msg.ReplyCtx, err.Error())
		return
	}
	if supportsCards(p) {
		e.replyWithCard(p, msg.ReplyCtx, e.listCard(page))
		return
	}
	e.reply(p, msg.ReplyCtx, e.listText(page))
}

func (e *Engine) listText(page sessionListPage) string {
	if page.total == 0 {
		if page.request.name != "" {
			return e.i18n.Tf(MsgListTitle, page.name, 0) + e.i18n.T(MsgListEmpty)
		}
		return e.i18n.T(MsgListEmpty)
	}
	var sb strings.Builder
	if page.pages > 1 {
		sb.WriteString(e.i18n.Tf(MsgListTitlePaged, page.name, page.total, page.request.page, page.pages))
	} else {
		sb.WriteString(e.i18n.Tf(MsgListTitle, page.name, page.total))
	}
	for _, row := range page.rows {
		sb.WriteString(row.text)
		sb.WriteByte('\n')
	}
	if page.pages > 1 {
		sb.WriteString(e.listPageHint(page.request, page.pages))
	}
	sb.WriteString(e.i18n.T(MsgListSwitchHint))
	return sb.String()
}

func (e *Engine) renderListCard(sessionKey string, page int) (*Card, error) {
	return e.renderSessionListCard(sessionKey, listRequest{page: page})
}

func (e *Engine) renderSessionListCard(key string, request listRequest) (*Card, error) {
	agent, sessions := e.sessionContextForKey(key)
	page, err := e.sessionList(sessionBackend{agent, sessions}, key, request)
	if err != nil {
		return nil, err
	}
	return e.listCard(page), nil
}

func (e *Engine) listCard(page sessionListPage) *Card {
	if page.total == 0 {
		return e.simpleCard(e.i18n.Tf(MsgCardTitleSessions, page.name, 0), "turquoise", e.i18n.T(MsgListEmpty))
	}
	n := page.request.page
	title := e.i18n.Tf(MsgCardTitleSessions, page.name, page.total)
	if page.pages > 1 {
		title = e.i18n.Tf(MsgCardTitleSessionsPaged, page.name, page.total, n, page.pages)
	}
	cb := NewCard().Title(title, "turquoise")
	flag := page.request.flag()
	for _, row := range page.rows {
		btnType := "default"
		if row.active {
			btnType = "primary"
		}
		action := fmt.Sprintf("act:/switch %d", row.number)
		if flag != "" || len(e.sessionAgents.sources) > 0 {
			// A user may click an older card after viewing a different list.
			// Bind the button to the source and exact ID, not a stale index.
			selector := flag
			if selector == "" {
				selector = " -" + page.name
			}
			action = "act:/switch" + selector + " " + row.id
		}
		cb.ListItemBtn(row.text, fmt.Sprintf("#%d", row.number), btnType, action)
	}
	var nav []CardButton
	if n > 1 {
		nav = append(nav, e.cardPrevButton(fmt.Sprintf("nav:/list%s %d", flag, n-1)))
	}
	nav = append(nav, e.cardBackButton())
	if n < page.pages {
		nav = append(nav, e.cardNextButton(fmt.Sprintf("nav:/list%s %d", flag, n+1)))
	}
	cb.Buttons(nav...)
	if page.pages > 1 {
		cb.Note(e.listPageHint(page.request, page.pages))
	}
	return cb.Build()
}
