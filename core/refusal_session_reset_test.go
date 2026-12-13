package core

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Captured from a real cc-connect session on 2026-12-07 (Claude Code turn reply).
const reasoningExtractionReply = "API Error: Opus 5.5's safeguards flagged this message (https://www.anthropic.com/legal/aup).\n\n" +
	"It looked like a request for Claude's internal reasoning. Asking for its thinking, a context dump or a session transcript can trigger this.\n\n" +
	"Details: `[reasoning_extraction]`\n\nMessage ID: msg_011ChnK8HGKG1E2UnpXzx9aK"

func TestIsReasoningExtractionRefusal(t *testing.T) {
	if !isReasoningExtractionRefusal(reasoningExtractionReply) {
		t.Fatal("captured reasoning_extraction reply not detected")
	}
	for _, text := range []string{
		"normal answer",
		"Opus 5.5's safeguards flagged this session. Opus 4.8 is answering instead.\n\nDetails: `[cyber]`",
		"we talked about reasoning_extraction earlier",
	} {
		if isReasoningExtractionRefusal(text) {
			t.Errorf("unexpected match: %q", text)
		}
	}
}

// After a reasoning_extraction refusal the chat gets a new session: the old
// agent session ID is cleared, a fresh agent process serves the next message,
// and the user is told to ask again.
func TestReasoningExtractionRefusalResetsSession(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	first := newQueuingSession("flagged-agent-session")
	second := newQueuingSession("fresh-agent-session")
	started := 0
	agent := &controllableAgent{startSessionFn: func(_ context.Context, resumeID string) (AgentSession, error) {
		started++
		if started == 1 {
			return first, nil
		}
		if resumeID != "" {
			t.Errorf("second start resumes %q, want a fresh session", resumeID)
		}
		return second, nil
	}}
	e := NewEngine("test", agent, []Platform{p}, "", LangChinese)

	key := "test:user1"
	msg := func(content string) *Message {
		return &Message{SessionKey: key, Platform: "test", UserID: "u1", UserName: "user", Content: content, ReplyCtx: "ctx"}
	}

	e.handleMessage(p, msg("所以现在情况是怎么样?"))
	waitForQueuedSends(t, first, 1)
	old := e.sessions.GetOrCreateActive(key)
	first.events <- Event{Type: EventResult, Content: reasoningExtractionReply, Done: true, SessionID: "flagged-agent-session"}

	deadline := time.Now().Add(2 * time.Second)
	for e.sessions.GetOrCreateActive(key).ID == old.ID {
		if time.Now().After(deadline) {
			t.Fatalf("active session still %s; replies: %q", old.ID, p.getSent())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := old.GetAgentSessionID(); got != "" {
		t.Errorf("old session agent ID = %q, want cleared", got)
	}
	if old.HistoryLen() != 0 {
		t.Errorf("old session history len = %d, want 0", old.HistoryLen())
	}
	waitFor(t, func() bool {
		for _, line := range p.getSent() {
			if strings.Contains(line, "已自动新建会话") {
				return true
			}
		}
		return false
	}, "reset notice")

	e.handleMessage(p, msg("重新问一次"))
	waitForQueuedSends(t, second, 1)
	if started != 2 {
		t.Fatalf("agent sessions started = %d, want 2", started)
	}
	second.events <- Event{Type: EventResult, Content: "ok", Done: true}
	waitForSessionIdle(t, e.sessions.GetOrCreateActive(key))
}

func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
