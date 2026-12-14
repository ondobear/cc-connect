package core

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

// turnSteerSession models Codex app-server: TurnActive plus a steer-only
// SteerTurn. Send must not be used for a steer (it would open a new turn).
type turnSteerSession struct {
	stubAgentSession
	mu        sync.Mutex
	active    bool
	steerOK   bool
	steerErr  error
	steered   []string
	sendCalls int
}

func (s *turnSteerSession) TurnActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *turnSteerSession) SteerTurn(prompt, _ string, _ []ImageAttachment, _ []FileAttachment) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steered = append(s.steered, prompt)
	return s.steerOK, s.steerErr
}

func (s *turnSteerSession) Send(string, string, []ImageAttachment, []FileAttachment) error {
	s.mu.Lock()
	s.sendCalls++
	s.mu.Unlock()
	return nil
}

// sendOnlyTurnSession reports turn activity but cannot take a mid-turn
// message: there is no SteerTurn, and a plain Send would open a second turn.
type sendOnlyTurnSession struct {
	stubAgentSession
	sent []string
}

func (s *sendOnlyTurnSession) TurnActive() bool { return true }
func (s *sendOnlyTurnSession) Send(p string, _ string, _ []ImageAttachment, _ []FileAttachment) error {
	s.sent = append(s.sent, p)
	return nil
}

func steerFixture(agentSession AgentSession) (*Engine, *stubPlatformEngine, *interactiveState, *Session) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangChinese)
	st := &interactiveState{agentSession: agentSession, platform: p}
	s := e.sessions.GetOrCreateActive("test:chat")
	return e, p, st, s
}

func steerMsg(text string) *Message {
	return &Message{SessionKey: "test:chat", Platform: "test", UserID: "u", Content: text, MessageID: "m1", ReplyCtx: "ctx"}
}

func TestSteerIntoRunningTurn_UsesTurnSteerer(t *testing.T) {
	agent := &turnSteerSession{active: true, steerOK: true}
	e, p, st, s := steerFixture(agent)
	if !e.steerIntoRunningTurn(p, steerMsg("先别改测试"), st, s, e.sessions) {
		t.Fatal("steer should be delivered into the running turn")
	}
	if len(agent.steered) != 1 || !strings.Contains(agent.steered[0], "先别改测试") {
		t.Fatalf("steered = %v, want the message", agent.steered)
	}
	if agent.sendCalls != 0 {
		t.Fatal("a TurnSteerer must not be steered through Send")
	}
	if got := p.getSent(); len(got) != 1 || !strings.Contains(got[0], "已插话") {
		t.Fatalf("replies = %v, want the steer acknowledgement", got)
	}
}

// The turn finished between TurnActive and the write: fall back to the queue
// instead of acknowledging a message no turn will read.
func TestSteerIntoRunningTurn_TurnEndedFallsBackToQueue(t *testing.T) {
	agent := &turnSteerSession{active: true, steerOK: false}
	e, p, st, s := steerFixture(agent)
	if e.steerIntoRunningTurn(p, steerMsg("hello"), st, s, e.sessions) {
		t.Fatal("undelivered steer must take the normal path")
	}
	if len(p.getSent()) != 0 {
		t.Fatal("no acknowledgement when the steer was not delivered")
	}
}

func TestSteerIntoRunningTurn_SteerErrorFallsBackToQueue(t *testing.T) {
	agent := &turnSteerSession{active: true, steerOK: true, steerErr: errors.New("turn/steer: no active turn")}
	e, p, st, s := steerFixture(agent)
	if e.steerIntoRunningTurn(p, steerMsg("hello"), st, s, e.sessions) {
		t.Fatal("failed steer must take the normal path")
	}
}

func TestSteerIntoRunningTurn_IdleTurnNotSteered(t *testing.T) {
	agent := &turnSteerSession{active: false, steerOK: true}
	e, p, st, s := steerFixture(agent)
	if e.steerIntoRunningTurn(p, steerMsg("hello"), st, s, e.sessions) {
		t.Fatal("an idle agent must not be steered")
	}
	if len(agent.steered) != 0 {
		t.Fatal("SteerTurn called for an idle agent")
	}
}

func TestSteerIntoRunningTurn_SlashCommandNotSteered(t *testing.T) {
	agent := &turnSteerSession{active: true, steerOK: true}
	e, p, st, s := steerFixture(agent)
	if e.steerIntoRunningTurn(p, steerMsg("/stop"), st, s, e.sessions) {
		t.Fatal("slash commands must take the command path")
	}
}

// An agent that reports turn activity but has no TurnSteerer is queued, never
// steered through Send: Send would open a second turn while the first runs.
func TestSteerIntoRunningTurn_WithoutTurnSteererQueues(t *testing.T) {
	agent := &sendOnlyTurnSession{}
	e, p, st, s := steerFixture(agent)
	if e.steerIntoRunningTurn(p, steerMsg("换个方向"), st, s, e.sessions) {
		t.Fatal("an agent without TurnSteerer must take the normal queueing path")
	}
	if len(agent.sent) != 0 {
		t.Fatalf("sent = %v, want no Send fallback", agent.sent)
	}
	if len(p.getSent()) != 0 {
		t.Fatal("no acknowledgement for a message that was not steered")
	}
}
