package core

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestTurnProgress_TwoMinuteWindowsBeyondFiveMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &stubPlatformEngine{n: "test"}
		e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangChinese)
		defer e.cancel()
		e.SetDisplayConfig(DisplayCfg{Mode: "quiet"})
		s := e.sessions.GetOrCreateActive("test:chat")
		gen, _ := s.TryLock()
		defer s.Unlock(gen)
		as := newControllableSession("turn")
		state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
		go e.processInteractiveEvents(state, s, e.sessions, "test:chat", "m", time.Now(), nil, nil, "ctx", gen)
		as.events <- Event{Type: EventThinking, Content: "private"}
		as.events <- Event{Type: EventThinking, Content: "检查完成", PublicProgress: true}
		as.events <- Event{Type: EventThinking, Content: "检查完成", PublicProgress: true}
		as.events <- Event{Type: EventText, Content: "准备"}
		as.events <- Event{Type: EventText, Content: "测试"}
		as.events <- Event{Type: EventToolUse, ToolName: "Bash", ToolInput: "secret"}
		as.events <- Event{Type: EventToolResult, ToolResult: "private result"}
		synctest.Wait()
		time.Sleep(119 * time.Second)
		if len(p.getSent()) != 0 {
			t.Fatal("premature notification")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		got := p.getSent()
		if len(got) != 1 || strings.Count(got[0], "检查完成") != 1 || !strings.Contains(got[0], "准备测试") ||
			!strings.Contains(got[0], "2 分钟") || !strings.Contains(got[0], "工具 1 次") ||
			strings.Contains(got[0], "private") || strings.Contains(got[0], "secret") {
			t.Fatalf("first window: %q", got)
		}
		as.events <- Event{Type: EventThinking, Content: "正在验证", PublicProgress: true}
		as.events <- Event{Type: EventToolUse}
		as.events <- Event{Type: EventText, Content: "最终答复"}
		synctest.Wait()
		time.Sleep(8 * time.Minute)
		synctest.Wait()
		got = p.getSent()
		if len(got) != 5 || !strings.Contains(got[1], "正在验证") || strings.Contains(got[1], "准备测试") ||
			strings.Contains(strings.Join(got, ""), "最终答复") || strings.Contains(got[2], "正在验证") ||
			!strings.Contains(got[4], "10 分钟") {
			t.Fatalf("subsequent windows: %q", got)
		}
		as.events <- Event{Type: EventResult, Done: true}
		synctest.Wait()
		time.Sleep(4 * time.Minute)
		got = p.getSent()
		if len(got) != 6 || !strings.Contains(got[5], "最终答复") || strings.Contains(got[5], "准备测试") {
			t.Fatalf("final reply: %q", got)
		}
	})
}

func TestTurnProgress_QueuedTurnGetsFreshWindowAndResultOnlyAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &stubPlatformEngine{n: "test"}
		next := &stubPlatformEngine{n: "next"}
		e := NewEngine("test", &stubAgent{}, []Platform{p, next}, "", LangChinese)
		defer e.cancel()
		e.SetDisplayConfig(DisplayCfg{Mode: "quiet"})
		s := e.sessions.GetOrCreateActive("test:chat")
		gen, _ := s.TryLock()
		defer s.Unlock(gen)
		as := newControllableSession("turn")
		state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx",
			pendingMessages: []queuedMessage{{messageID: "next", platform: next, replyCtx: "ctx2", content: "接下来"}}}
		go e.processInteractiveEvents(state, s, e.sessions, "test:chat", "m", time.Now(), nil, nil, "ctx", gen)
		as.events <- Event{Type: EventThinking, Content: "old note", PublicProgress: true}
		time.Sleep(time.Minute)
		as.events <- Event{Type: EventResult, Done: true, Content: "first answer"}
		synctest.Wait()
		as.events <- Event{Type: EventText, Content: "new note"}
		as.events <- Event{Type: EventToolUse}
		time.Sleep(90 * time.Second)
		if len(next.getSent()) != 0 {
			t.Fatal("timer carried over from previous turn")
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		as.events <- Event{Type: EventResult, Done: true, Content: "second answer"}
		synctest.Wait()
		got := next.getSent()
		if len(got) != 2 || !strings.Contains(got[0], "new note") || strings.Contains(got[0], "old note") ||
			!strings.Contains(got[1], "second answer") || strings.Contains(got[1], "new note") || len(p.getSent()) != 1 {
			t.Fatalf("first=%q queued=%q", p.getSent(), got)
		}
	})
}

func TestTurnProgress_StopAndLockReplacement(t *testing.T) {
	for _, action := range []string{"stop", "replace", "finish"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &stubPlatformEngine{n: "test"}
				e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangChinese)
				defer e.cancel()
				s := e.sessions.GetOrCreateActive("test:chat")
				gen, _ := s.TryLock()
				as := newControllableSession("turn")
				state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
				go e.processInteractiveEvents(state, s, e.sessions, "test:chat", "m", time.Now(), nil, nil, "ctx", gen)
				synctest.Wait()
				switch action {
				case "stop":
					state.markStopped()
				case "replace":
					s.ForceUnlock()
					s.TryLock()
				case "finish":
					as.events <- Event{Type: EventResult, Done: true, Content: "done"}
				}
				synctest.Wait()
				time.Sleep(6 * time.Minute)
				state.markStopped()
				synctest.Wait()
				if got := p.getSent(); strings.Contains(strings.Join(got, ""), "仍在处理") {
					t.Fatalf("unexpected progress: %q", got)
				}
			})
		})
	}
}
