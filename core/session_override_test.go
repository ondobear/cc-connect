package core

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseSessionOverridePrefix(t *testing.T) {
	cases := []struct {
		in          string
		wantRest    string
		wantModel   string
		wantEffort  string
		wantClear   bool
		wantPresent bool
	}{
		{"〔opus/high〕 查单", "查单", "opus", "high", false, true},
		{"〔sonnet〕 你好", "你好", "sonnet", "", false, true},
		{"〔/low〕 你好", "你好", "", "low", false, true},
		{"〔default〕 你好", "你好", "", "", true, true},
		{"〔-〕 你好", "你好", "", "", true, true},
		{"〔opus/high〕\n下一行", "下一行", "opus", "high", false, true},
		{"〔bad/xxx〕 你好", "〔bad/xxx〕 你好", "", "", false, false},
		{"〔opus/high〕", "〔opus/high〕", "", "", false, false},
		{"〔〕 你好", "〔〕 你好", "", "", false, false},
		{"普通消息", "普通消息", "", "", false, false},
		{"前面〔opus/high〕 后面", "前面〔opus/high〕 后面", "", "", false, false},
	}
	for _, c := range cases {
		rest, ov := parseSessionOverridePrefix(c.in)
		if rest != c.wantRest || ov.model != c.wantModel || ov.effort != c.wantEffort ||
			ov.clear != c.wantClear || ov.present != c.wantPresent {
			t.Errorf("parseSessionOverridePrefix(%q) = rest %q ov %+v; want rest %q model %q effort %q clear %v present %v",
				c.in, rest, ov, c.wantRest, c.wantModel, c.wantEffort, c.wantClear, c.wantPresent)
		}
	}
}

func TestApplySessionOverride(t *testing.T) {
	s := &Session{}
	if !applySessionOverride(s, sessionOverrideMarker{model: "opus", effort: "high", present: true}) {
		t.Fatal("first apply should report a change")
	}
	if s.GetModelOverride() != "opus" || s.GetEffortOverride() != "high" {
		t.Fatalf("stored = %q/%q, want opus/high", s.GetModelOverride(), s.GetEffortOverride())
	}
	if applySessionOverride(s, sessionOverrideMarker{model: "opus", effort: "high", present: true}) {
		t.Fatal("re-applying the same values must report no change")
	}
	// Effort-only marker keeps the model override and vice versa.
	if !applySessionOverride(s, sessionOverrideMarker{effort: "low", present: true}) {
		t.Fatal("effort-only apply should report a change")
	}
	if s.GetModelOverride() != "opus" || s.GetEffortOverride() != "low" {
		t.Fatalf("stored = %q/%q, want opus/low", s.GetModelOverride(), s.GetEffortOverride())
	}
	if !applySessionOverride(s, sessionOverrideMarker{clear: true, present: true}) {
		t.Fatal("clear should report a change")
	}
	if s.GetModelOverride() != "" || s.GetEffortOverride() != "" {
		t.Fatalf("stored = %q/%q, want empty after clear", s.GetModelOverride(), s.GetEffortOverride())
	}
	if applySessionOverride(s, sessionOverrideMarker{}) {
		t.Fatal("absent marker must not change anything")
	}
}

func TestHandleMessage_SessionRotateOnContext(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	agentSession := newResultAgentSession("fresh reply")
	agent := &resultAgent{session: agentSession}
	e := NewEngine("test", agent, []Platform{p}, "", LangEnglish)
	e.SetSessionRotateTokens(150000)

	key := "test:user1"
	old := e.sessions.GetOrCreateActive(key)
	old.AddHistory("user", "stale context")
	old.SetAgentSessionID("old-session", "stub")
	old.SetLastContextTokens(200000)

	msg := &Message{
		SessionKey: key,
		Platform:   "test",
		UserID:     "u1",
		UserName:   "user",
		Content:    "hello after big context",
		ReplyCtx:   "ctx",
	}
	e.handleMessage(p, msg)

	sent := waitForPlatformSend(p, 2, 2*time.Second)
	active := e.sessions.GetOrCreateActive(key)
	if active.ID == old.ID {
		t.Fatalf("expected a new active session after context auto-rotate, sent=%v", sent)
	}
	if len(sent) == 0 || !strings.Contains(sent[0], "context") {
		t.Fatalf("first reply = %v, want context auto-rotate notice", sent)
	}
	if got := old.GetAgentSessionID(); got != "old-session" {
		t.Fatalf("old session agent id = %q, want preserved", got)
	}
	if got := old.GetLastContextTokens(); got != 200000 {
		t.Fatalf("old session last context tokens = %d, want 200000 preserved", got)
	}
	if got := active.GetLastContextTokens(); got != 0 {
		t.Fatalf("new session last context tokens = %d, want 0", got)
	}
	if got := sent[len(sent)-1]; got != "fresh reply" {
		t.Fatalf("final reply = %q, want fresh reply", got)
	}
}

func TestSessionRotateOnContext_SnapshotRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	sm := NewSessionManager(path)
	const key = "test:receipt"
	s := sm.GetOrCreateActive(key)
	s.SetAgentSessionID("old-session", "stub")
	s.SetLastContextTokens(228891)
	s.SetModelOverride("sample", "low")
	sm.Save()
	restored := NewSessionManager(path).GetOrCreateActive(key)
	if restored.GetLastContextTokens() != 228891 || restored.GetModelOverride() != "sample" || restored.GetEffortOverride() != "low" {
		t.Fatalf("rotation state after restart = %d, %q/%q", restored.GetLastContextTokens(), restored.GetModelOverride(), restored.GetEffortOverride())
	}
}

func TestSessionRotateOnContext_ResetWhenBackendChanges(t *testing.T) {
	s := &Session{AgentSessionID: "old", AgentType: "stub", LastContextTokens: 228891}
	s.SetAgentInfo("old", "stub", "rename")
	if s.GetLastContextTokens() != 228891 {
		t.Fatal("rename must preserve usage")
	}
	s.SetAgentSessionID("replacement", "stub")
	if s.GetLastContextTokens() != 0 {
		t.Fatal("new session inherited the old context size")
	}
}

type rotationHistoryAgent struct {
	*resultAgent
	lookup func(string) *ContextUsage
}

func (a *rotationHistoryAgent) StoredContextUsage(id string) *ContextUsage {
	return a.lookup(id)
}

func TestSessionRotateOnContext_Preflight(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		threshold, saved, recovered int
		read, rotate                bool
	}{
		{"legacy", 150000, 0, 228891, true, true},
		{"at threshold", 150000, 0, 150000, true, true},
		{"small", 150000, 0, 50000, true, false},
		{"unavailable", 150000, 0, 0, true, false},
		{"disabled", 0, 0, 228891, false, false},
		{"already saved", 150000, 50000, 228891, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &stubPlatformEngine{n: "test"}
			var lookups []string
			a := &rotationHistoryAgent{&resultAgent{session: newResultAgentSession("answer")}, func(id string) *ContextUsage {
				lookups = append(lookups, id)
				if tc.recovered == 0 {
					return nil
				}
				return &ContextUsage{UsedTokens: tc.recovered}
			}}
			e := NewEngine("test", a, []Platform{p}, "", LangEnglish)
			defer e.Stop()
			e.SetSessionRotateTokens(tc.threshold)
			const key = "test:legacy"
			old := e.sessions.GetOrCreateActive(key)
			old.SetAgentSessionID("legacy-id", a.Name())
			old.SetLastContextTokens(tc.saved)
			e.handleMessage(p, &Message{SessionKey: key, Platform: p.Name(), UserID: "legacy", Content: "question", ReplyCtx: "ctx"})
			n := 1
			if tc.rotate {
				n++
			}
			sent := waitForPlatformSend(p, n, time.Second)
			if (len(lookups) != 0) != tc.read || (tc.read && (len(lookups) != 1 || lookups[0] != "legacy-id")) {
				t.Fatalf("preflight lookups %v, expected read=%v", lookups, tc.read)
			}
			if got := e.sessions.GetOrCreateActive(key).ID != old.ID; got != tc.rotate || len(sent) != n || sent[n-1] != "answer" {
				t.Fatalf("rotated=%v, sent=%v", got, sent)
			}
		})
	}
}

func TestHandleMessage_SessionRotateOnContext_BelowThreshold(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	agent := &resultAgent{session: newResultAgentSession("normal reply")}
	e := NewEngine("test", agent, []Platform{p}, "", LangEnglish)
	e.SetSessionRotateTokens(150000)

	key := "test:user1"
	old := e.sessions.GetOrCreateActive(key)
	old.AddHistory("user", "small context")
	old.SetAgentSessionID("old-session", "stub")
	old.SetLastContextTokens(50000)

	e.handleMessage(p, &Message{
		SessionKey: key, Platform: "test", UserID: "u1", UserName: "user",
		Content: "hello", ReplyCtx: "ctx",
	})

	sent := waitForPlatformSend(p, 1, 2*time.Second)
	if len(sent) != 1 || sent[0] != "normal reply" {
		t.Fatalf("sent = %v, want only the normal reply", sent)
	}
	if active := e.sessions.GetOrCreateActive(key); active.ID != old.ID {
		t.Fatalf("session rotated below threshold: active=%s old=%s", active.ID, old.ID)
	}
}

type overrideCapturingAgent struct {
	*resultAgent
	mu   sync.Mutex
	seen []SessionStartOverrides
}

func (a *overrideCapturingAgent) StartSession(ctx context.Context, sessionID string) (AgentSession, error) {
	o := SessionStartOverridesFromContext(ctx)
	a.mu.Lock()
	a.seen = append(a.seen, o)
	a.mu.Unlock()
	return a.resultAgent.StartSession(ctx, sessionID)
}

func TestHandleMessage_SessionModelOverrideMarker(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	sess := newResultAgentSession("ok")
	agent := &overrideCapturingAgent{resultAgent: &resultAgent{session: sess}}
	e := NewEngine("test", agent, []Platform{p}, "", LangEnglish)

	key := "test:user1"
	e.handleMessage(p, &Message{
		SessionKey: key, Platform: "test", UserID: "u1", UserName: "user",
		Content: "〔opus/high〕 查一下", ReplyCtx: "ctx",
	})

	sent := waitForPlatformSend(p, 1, 2*time.Second)
	if len(sent) != 1 || sent[0] != "ok" {
		t.Fatalf("sent = %v, want ok", sent)
	}
	active := e.sessions.GetOrCreateActive(key)
	if active.GetModelOverride() != "opus" || active.GetEffortOverride() != "high" {
		t.Fatalf("session override = %q/%q, want opus/high", active.GetModelOverride(), active.GetEffortOverride())
	}
	agent.mu.Lock()
	seen := append([]SessionStartOverrides(nil), agent.seen...)
	agent.mu.Unlock()
	if len(seen) == 0 || seen[0].Model != "opus" || seen[0].Effort != "high" {
		t.Fatalf("StartSession context overrides = %+v, want opus/high", seen)
	}
	// The marker itself must not reach the agent as part of the message.
	if len(sess.sentPrompts) == 0 || strings.Contains(sess.sentPrompts[0], "〔opus/high〕") {
		t.Fatalf("agent prompt still carries marker: %v", sess.sentPrompts)
	}
}
