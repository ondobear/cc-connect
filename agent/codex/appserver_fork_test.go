package codex

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

const activeWriterMsg = "failed to initialize thread persistence: thread-store conflict: thread t-locked already has an active writer"

func TestIsActiveWriterConflict(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("Session not found"), false},
		{errors.New(activeWriterMsg), true},
		{errors.New("Thread-Store Conflict: busy"), true},
	} {
		if got := isActiveWriterConflict(tc.err); got != tc.want {
			t.Errorf("isActiveWriterConflict(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

// A resume blocked by another writer forks the thread, keeps the history and
// switches the session to the fork.
func TestAppServerSession_ResumeActiveWriterForksThread(t *testing.T) {
	s, stdin := newSendTestSession(t, "")
	done := make(chan error, 1)
	go func() { done <- s.ensureThread("t-locked") }()

	resume := waitForClientRequest(t, stdin)
	if resume.Method != "thread/resume" {
		t.Fatalf("first request = %q, want thread/resume", resume.Method)
	}
	stdin.Reset()
	s.handleResponse(rpcResponseEnvelope{ID: resume.ID, Error: &rpcError{Message: activeWriterMsg}})

	fork := waitForClientRequest(t, stdin)
	if fork.Method != "thread/fork" {
		t.Fatalf("second request = %q, want thread/fork", fork.Method)
	}
	if fork.Params["threadId"] != "t-locked" || fork.Params["excludeTurns"] != true {
		t.Fatalf("fork params = %v, want threadId=t-locked excludeTurns=true", fork.Params)
	}
	if _, ok := fork.Params["lastTurnId"]; ok {
		t.Fatal("fork must keep the whole history, got lastTurnId")
	}
	if _, ok := fork.Params["persistExtendedHistory"]; ok {
		t.Fatal("thread/fork does not accept persistExtendedHistory")
	}
	result, _ := json.Marshal(map[string]any{"cwd": "/w", "model": "gpt-x", "thread": map[string]string{"id": "t-fork-123456"}})
	s.handleResponse(rpcResponseEnvelope{ID: fork.ID, Result: result})

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ensureThread() = %v, want fork to recover", err)
		}
	case <-time.After(time.Second):
		t.Fatal("ensureThread did not return")
	}
	if got := s.CurrentSessionID(); got != "t-fork-123456" {
		t.Fatalf("session id = %q, want forked thread", got)
	}
	warn := s.StartupWarning()
	if !strings.Contains(warn, "t-locked") || !strings.Contains(warn, "t-fork-1") {
		t.Fatalf("StartupWarning() = %q, want both thread ids", warn)
	}
}

func TestAppServerSession_ResumeOtherErrorDoesNotFork(t *testing.T) {
	s, stdin := newSendTestSession(t, "")
	done := make(chan error, 1)
	go func() { done <- s.ensureThread("t-gone") }()
	resume := waitForClientRequest(t, stdin)
	stdin.Reset()
	s.handleResponse(rpcResponseEnvelope{ID: resume.ID, Error: &rpcError{Message: "thread not found"}})
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("ensureThread() = %v, want original error", err)
		}
	case <-time.After(time.Second):
		t.Fatal("ensureThread did not return")
	}
	if strings.Contains(stdin.String(), "thread/fork") {
		t.Fatal("unrelated resume errors must not fork")
	}
	if s.StartupWarning() != "" {
		t.Fatal("no warning expected without a fork")
	}
}

func TestAppServerSession_ForkFailureKeepsConflictError(t *testing.T) {
	s, stdin := newSendTestSession(t, "")
	done := make(chan error, 1)
	go func() { done <- s.ensureThread("t-locked") }()
	resume := waitForClientRequest(t, stdin)
	stdin.Reset()
	s.handleResponse(rpcResponseEnvelope{ID: resume.ID, Error: &rpcError{Message: activeWriterMsg}})
	fork := waitForClientRequest(t, stdin)
	s.handleResponse(rpcResponseEnvelope{ID: fork.ID, Error: &rpcError{Message: "fork unsupported"}})
	select {
	case err := <-done:
		// The engine maps this text to the "open in another client" notice.
		if err == nil || !strings.Contains(err.Error(), "active writer") || !strings.Contains(err.Error(), "fork unsupported") {
			t.Fatalf("ensureThread() = %v, want conflict + fork failure", err)
		}
	case <-time.After(time.Second):
		t.Fatal("ensureThread did not return")
	}
}

func TestAppServerSession_TurnActiveFollowsTurnLifecycle(t *testing.T) {
	s, _ := newSendTestSession(t, "")
	if s.TurnActive() {
		t.Fatal("idle session reports an active turn")
	}
	s.handleNotification("turn/started", notificationProbe(t, map[string]any{"threadId": "thread-1", "turn": map[string]any{"id": "turn-9"}}))
	if !s.TurnActive() {
		t.Fatal("turn/started must mark the turn active")
	}
	s.handleNotification("turn/completed", notificationProbe(t, map[string]any{"threadId": "thread-1", "turn": map[string]any{"id": "turn-9", "status": "completed"}}))
	if s.TurnActive() {
		t.Fatal("turn/completed must clear the active turn")
	}
	if ev := waitForEvent(t, s.events); ev.Type != core.EventResult {
		t.Fatalf("event = %v, want result", ev.Type)
	}
}

func TestAppServerSession_SteerTurnUsesTurnSteer(t *testing.T) {
	s, stdin := newSendTestSession(t, "turn-1")
	type out struct {
		ok  bool
		err error
	}
	done := make(chan out, 1)
	go func() {
		ok, err := s.SteerTurn("also check the tests", "m1", nil, nil)
		done <- out{ok, err}
	}()
	req := waitForClientRequest(t, stdin)
	if req.Method != "turn/steer" || req.Params["expectedTurnId"] != "turn-1" {
		t.Fatalf("request = %s %v, want turn/steer on turn-1", req.Method, req.Params)
	}
	result, _ := json.Marshal(map[string]string{"turnId": "turn-1"})
	s.handleResponse(rpcResponseEnvelope{ID: req.ID, Result: result})
	select {
	case r := <-done:
		if !r.ok || r.err != nil {
			t.Fatalf("SteerTurn() = %v, %v; want delivered", r.ok, r.err)
		}
	case <-time.After(time.Second):
		t.Fatal("SteerTurn did not return")
	}
}

// The steer path must never open a new turn: when the turn ended in the
// meantime the engine queues the message instead.
func TestAppServerSession_SteerTurnIdleDoesNotStartTurn(t *testing.T) {
	s, stdin := newSendTestSession(t, "")
	ok, err := s.SteerTurn("late message", "m2", nil, nil)
	if ok || err != nil {
		t.Fatalf("SteerTurn() = %v, %v; want not delivered", ok, err)
	}
	if stdin.String() != "" {
		t.Fatalf("idle steer wrote %q, want nothing", stdin.String())
	}
}

func TestAppServerSession_SteerTurnRejectedReportsError(t *testing.T) {
	s, stdin := newSendTestSession(t, "turn-1")
	done := make(chan error, 1)
	go func() {
		_, err := s.SteerTurn("x", "m3", nil, nil)
		done <- err
	}()
	req := waitForClientRequest(t, stdin)
	s.handleResponse(rpcResponseEnvelope{ID: req.ID, Error: &rpcError{Message: "no active turn"}})
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("want error when turn/steer is rejected")
		}
	case <-time.After(time.Second):
		t.Fatal("SteerTurn did not return")
	}
	if s.TurnActive() {
		t.Fatal("a rejected steer must release the stale turn id")
	}
}

// Reset drops what was written so the next waitForClientRequest sees the
// following request instead of the first line again.
func (w *lockedWriteCloser) Reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Reset()
}
