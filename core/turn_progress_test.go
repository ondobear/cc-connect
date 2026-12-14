package core

import (
	"strings"
	"testing"
	"time"
)

// A turn that runs for minutes without a reply used to look like a dead bot.
// The watcher posts a few notices while the session stays busy.
func TestWatchTurnProgress_NoticesWhileBusy(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangChinese)
	s := e.sessions.GetOrCreateActive("test:chat")
	gen, ok := s.TryLock()
	if !ok {
		t.Fatal("session should lock")
	}
	msg := &Message{SessionKey: "test:chat", Platform: "test", ReplyCtx: "ctx"}

	stop := e.watchTurnProgressWith(p, msg, s, 5*time.Millisecond, 5*time.Millisecond, 2)
	defer stop()

	time.Sleep(60 * time.Millisecond)
	if got := p.getSent(); len(got) != 2 {
		t.Fatalf("notices = %d (%v), want exactly the cap of 2", len(got), got)
	} else if !strings.Contains(got[0], "仍在处理") {
		t.Fatalf("notice = %q, want the localized still-working text", got[0])
	}
	s.Unlock(gen)
}

// Once the turn finishes (the session is no longer busy) the watcher stays
// quiet: a notice after the reply would just be noise.
func TestWatchTurnProgress_StopsWhenTurnEnds(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangChinese)
	s := e.sessions.GetOrCreateActive("test:chat")
	gen, ok := s.TryLock()
	if !ok {
		t.Fatal("session should lock")
	}
	msg := &Message{SessionKey: "test:chat", Platform: "test", ReplyCtx: "ctx"}

	stop := e.watchTurnProgressWith(p, msg, s, 40*time.Millisecond, 40*time.Millisecond, 3)
	defer stop()
	s.Unlock(gen)
	time.Sleep(120 * time.Millisecond)

	if got := p.getSent(); len(got) != 0 {
		t.Fatalf("sent = %v, want no notice after the turn ended", got)
	}
}

// The stop function returned to the caller ends the watcher immediately, so a
// finished turn never leaves a goroutine waiting to post.
func TestWatchTurnProgress_StopCancels(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangChinese)
	s := e.sessions.GetOrCreateActive("test:chat")
	gen, _ := s.TryLock()
	msg := &Message{SessionKey: "test:chat", Platform: "test", ReplyCtx: "ctx"}

	stop := e.watchTurnProgressWith(p, msg, s, 30*time.Millisecond, 30*time.Millisecond, 3)
	stop()
	time.Sleep(100 * time.Millisecond)
	s.Unlock(gen)

	if got := p.getSent(); len(got) != 0 {
		t.Fatalf("sent = %v, want nothing after stop", got)
	}
}
