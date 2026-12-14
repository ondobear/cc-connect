package core

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
)

func (e *Engine) cmdSwitch(p Platform, msg *Message, args []string) {
	agent, sessions, key, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	text, _ := e.switchSession(sessionBackend{agent, sessions}, msg.SessionKey, key, args, false)
	e.reply(p, msg.ReplyCtx, text)
}

func (e *Engine) switchFromCard(key, args string) (string, bool) {
	agent, sessions := e.sessionContextForKey(key)
	return e.switchSession(sessionBackend{agent, sessions}, key, e.interactiveKeyForSessionKey(key), strings.Fields(args), true)
}

// switchSession uses the source of the last list in this chat. A selector on
// /switch overrides that choice; older cards always specify their own source.
func (e *Engine) switchSession(current sessionBackend, key, interactiveKey string, args []string, card bool) (string, bool) {
	last := e.sessionAgents.lastList(key)
	name := last.agentName
	explicit := len(args) != 0 && strings.HasPrefix(args[0], "-")
	if explicit {
		name, args = strings.TrimPrefix(args[0], "-"), args[1:]
	}
	query := strings.TrimSpace(strings.Join(args, " "))
	if query == "" || (explicit && name == "") {
		return e.i18n.T(MsgSwitchUsage), false
	}
	target, err := e.sessionSourceFor(current, name)
	if err != nil {
		return err.Error(), false
	}
	rows, err := e.listCommandSessions(target.agent, target.sessions, key)
	if err != nil {
		return e.i18n.Tf(MsgError, err), false
	}
	matched := e.matchListedSession(target, rows, last, query, card && explicit)
	if matched == nil {
		return e.i18n.Tf(MsgSwitchNoMatch, query), false
	}

	// Keep the previous chat intact if a CLI or its project directory is
	// unavailable. Never resume in a different directory as a fallback.
	if dir := matched.WorkDir; dir != "" {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return e.i18n.Tf(MsgDirInvalidPath, dir), false
		}
	}
	source, alt := e.sessionAgents.sources[target.agent.Name()]
	if alt && target.sessions != current.sessions {
		target.agent, err = source.create()
		if err != nil {
			return e.i18n.Tf(MsgError, err), false
		}
	}

	e.cleanupInteractiveState(interactiveKey)
	if alt {
		if wd, ok := target.agent.(WorkDirSwitcher); ok && matched.WorkDir != "" {
			wd.SetWorkDir(matched.WorkDir)
		}
	} else {
		e.applySessionWorkDir(target.agent, matched.WorkDir)
	}
	id := matched.ID
	if localID, local := strings.CutPrefix(id, localSessionPrefix); local {
		if _, err := target.sessions.SwitchSession(key, localID); err != nil {
			return e.i18n.Tf(MsgError, err), false
		}
		id = localID
	} else {
		e.resumeListedSession(target, key, *matched)
	}
	e.selectChatAgent(key, target)

	displayName := target.sessions.GetSessionName(matched.ID)
	if displayName == "" {
		displayName = matched.Summary
	}
	if len(e.sessionAgents.sources) > 0 {
		displayName = "[" + sessionAgentLabel(target.agent) + "] " + displayName
	}
	return e.i18n.Tf(MsgSwitchSuccess, displayName, id[:min(len(id), 12)], matched.MessageCount), true
}

func (e *Engine) matchListedSession(target sessionBackend, rows []AgentSessionInfo, last listedSessions, query string, exact bool) *AgentSessionInfo {
	if n, err := strconv.Atoi(query); !exact && err == nil && last.agentName != "" && last.agentName == target.agent.Name() {
		if n < 1 || n > len(last.ids) {
			return nil
		}
		query = last.ids[n-1]
		exact = true
	}
	if !exact {
		return e.matchSession(rows, target.sessions, query)
	}
	for i := range rows {
		if rows[i].ID == query {
			return &rows[i]
		}
	}
	return nil
}

// A previously known session retains its original history. Only a fresh
// import needs to be seeded from the selected agent's transcript.
func (e *Engine) resumeListedSession(target sessionBackend, key string, row AgentSessionInfo) {
	switched := target.sessions.SwitchToAgentSession(key, row.ID, target.agent.Name(), row.Summary)
	if switched == nil || switched.HistoryLen() > 0 || row.MessageCount == 0 {
		return
	}
	if hp, ok := target.agent.(HistoryProvider); ok {
		entries, err := hp.GetSessionHistory(e.ctx, row.ID, 0)
		if err != nil {
			slog.Warn("switch: agent transcript read failed", "session_id", row.ID, "error", err)
		} else if switched.SeedHistoryIfEmpty(entries) {
			target.sessions.Save()
		}
	}
}
