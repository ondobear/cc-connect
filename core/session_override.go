package core

import (
	"context"
	"log/slog"
	"strings"
)

// SessionStartOverrides carries a session's model/effort choice from the
// engine to the agent that starts its process (local patch 0005). The agent
// reads it from the StartSession context, so the override applies only to the
// session being started and never mutates the shared project-level setting.
type SessionStartOverrides struct {
	Model  string
	Effort string
}

type sessionStartOverridesKey struct{}

// WithSessionStartOverrides returns ctx carrying the per-session overrides.
// A context with both fields empty is returned unchanged.
func WithSessionStartOverrides(ctx context.Context, o SessionStartOverrides) context.Context {
	if o.Model == "" && o.Effort == "" {
		return ctx
	}
	return context.WithValue(ctx, sessionStartOverridesKey{}, o)
}

// SessionStartOverridesFromContext returns the overrides carried by ctx, or
// zero values when the context has none.
func SessionStartOverridesFromContext(ctx context.Context) SessionStartOverrides {
	if ctx == nil {
		return SessionStartOverrides{}
	}
	o, _ := ctx.Value(sessionStartOverridesKey{}).(SessionStartOverrides)
	return o
}

// sessionOverrideMarker is the parsed 〔model/effort〕 message prefix.
type sessionOverrideMarker struct {
	model   string // empty: leave the current model override unchanged
	effort  string // empty: leave the current effort override unchanged
	clear   bool   // 〔default〕 / 〔-〕: reset both to the project default
	present bool
}

// normalizeSessionEffort accepts the effort names the Claude CLI understands.
func normalizeSessionEffort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "low", "medium", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(raw))
	case "med":
		return "medium"
	case "x-high", "extra-high", "extra_high":
		return "xhigh"
	default:
		return ""
	}
}

// parseSessionOverridePrefix reads an optional 〔model/effort〕 prefix at the
// start of a message. It returns the remaining text when the prefix is valid;
// otherwise it returns the original text unchanged with present=false. A
// marker without any following text, or with an unknown effort, is treated as
// ordinary prose so a message is never swallowed.
func parseSessionOverridePrefix(content string) (string, sessionOverrideMarker) {
	if !strings.HasPrefix(content, "〔") {
		return content, sessionOverrideMarker{}
	}
	end := strings.Index(content, "〕")
	if end < 0 || end > 48 {
		return content, sessionOverrideMarker{}
	}
	spec := strings.TrimSpace(strings.TrimPrefix(content[:end], "〔"))
	rest := strings.TrimLeft(content[end+len("〕"):], " \t\r\n")
	if spec == "" || rest == "" {
		return content, sessionOverrideMarker{}
	}
	if spec == "-" || strings.EqualFold(spec, "default") {
		return rest, sessionOverrideMarker{clear: true, present: true}
	}
	modelPart, effortPart := spec, ""
	if i := strings.Index(spec, "/"); i >= 0 {
		modelPart = strings.TrimSpace(spec[:i])
		effortPart = strings.TrimSpace(spec[i+1:])
	}
	modelPart = strings.TrimSpace(modelPart)
	if modelPart == "" && effortPart == "" {
		return content, sessionOverrideMarker{}
	}
	if effortPart != "" {
		eff := normalizeSessionEffort(effortPart)
		if eff == "" {
			return content, sessionOverrideMarker{}
		}
		effortPart = eff
	}
	if modelPart != "" && strings.ContainsAny(modelPart, " \t\r\n〔〕/") {
		return content, sessionOverrideMarker{}
	}
	return rest, sessionOverrideMarker{model: modelPart, effort: effortPart, present: true}
}

// applySessionOverride writes the marker's values onto the session. It returns
// true only when the stored override actually changed, so the caller knows to
// restart the live agent process. Callers persist via sessions.Save().
func applySessionOverride(session *Session, ov sessionOverrideMarker) bool {
	if session == nil || !ov.present {
		return false
	}
	oldM, oldE := session.GetModelOverride(), session.GetEffortOverride()
	newM, newE := oldM, oldE
	if ov.clear {
		newM, newE = "", ""
	} else {
		if ov.model != "" {
			newM = ov.model
		}
		if ov.effort != "" {
			newE = ov.effort
		}
	}
	if newM == oldM && newE == oldE {
		return false
	}
	session.SetModelOverride(newM, newE)
	return true
}

// maybeRotateSessionOnContext (local patch 0005, session_rotate_tokens) starts
// a fresh session at the next user message when the last finished turn
// reported a prompt of at least e.sessionRotateTokens tokens. The oversized
// transcript is left behind instead of compacted. The caller holds the
// session lock (lockGen) on entry; the returned new session is locked with
// newGen, or nil means keep the current session and lock.
func (e *Engine) maybeRotateSessionOnContext(p Platform, msg *Message, agent Agent, sessions *SessionManager, interactiveKey string, session *Session, lockGen uint64) (*Session, uint64) {
	if e.sessionRotateTokens <= 0 || session == nil {
		return nil, 0
	}
	tokens := session.GetLastContextTokens()
	// Older snapshots have no prompt size. Waiting until StartSession to
	// restore it would send the first message into the oversized transcript.
	if tokens == 0 {
		id := session.GetAgentSessionID()
		reader, ok := agent.(StoredContextUsageReporter)
		if !ok || id == "" || id == ContinueSession {
			return nil, 0
		}
		usage := reader.StoredContextUsage(id)
		if usage == nil || usage.UsedTokens <= 0 {
			return nil, 0
		}
		// Do not hold the session mutex over disk I/O or apply a stale
		// reading to another backend after a concurrent switch.
		session.mu.Lock()
		if session.AgentSessionID != id || session.lockGen != lockGen {
			session.mu.Unlock()
			return nil, 0
		}
		if session.LastContextTokens == 0 {
			session.LastContextTokens = usage.UsedTokens
		}
		tokens = session.LastContextTokens
		session.mu.Unlock()
	}
	if tokens < e.sessionRotateTokens {
		return nil, 0
	}
	if session.GetAgentSessionID() == "" && session.HistoryLen() == 0 {
		return nil, 0
	}
	slog.Info("auto-rotating session on context size",
		"session_key", msg.SessionKey,
		"session_id", session.ID,
		"last_context_tokens", tokens,
		"threshold", e.sessionRotateTokens,
	)

	newSession := sessions.NewSession(msg.SessionKey, "")
	newGen, ok := newSession.TryLock()
	if !ok {
		slog.Error("failed to lock new session after context auto-rotate; keeping the current session locked",
			"session_key", msg.SessionKey, "new_session", newSession.ID)
		return nil, 0
	}
	e.cleanupInteractiveState(interactiveKey)
	session.UnlockWithoutUpdate(lockGen)
	e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgSessionAutoResetContext, tokens/1000, e.sessionRotateTokens/1000))
	return newSession, newGen
}
