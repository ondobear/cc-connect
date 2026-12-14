package codex

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/chenhg5/cc-connect/core"
)

// threadForkResponse mirrors the fields of thread/fork that cc-connect uses.
type threadForkResponse struct {
	ActivePermissionProfile *appServerActivePermissionProfile `json:"activePermissionProfile"`
	Cwd                     string                            `json:"cwd"`
	Model                   string                            `json:"model"`
	ReasoningEffort         *string                           `json:"reasoningEffort"`
	Thread                  struct {
		ID string `json:"id"`
	} `json:"thread"`
}

// isActiveWriterConflict reports whether Codex refused to open a thread
// because another process (the Codex TUI, an IDE, another cc-connect chat)
// still holds its writer lock.
func isActiveWriterConflict(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "already has an active writer") ||
		strings.Contains(lower, "thread-store conflict")
}

// forkThread continues a locked thread on a fork of it. thread/fork copies the
// whole history into a new thread without touching the original, so the
// conversation context carries over and the other writer is left alone.
func (s *appServerSession) forkThread(sourceID string, cause error) error {
	slog.Warn("codex app-server: thread has an active writer, forking it",
		"thread_id", sourceID, "error", cause)
	params := s.threadRequestParams()
	delete(params, "persistExtendedHistory")
	delete(params, "experimentalRawEvents")
	params["threadId"] = sourceID
	params["excludeTurns"] = true

	var resp threadForkResponse
	if err := s.request("thread/fork", params, &resp); err != nil {
		return fmt.Errorf("%w (automatic fork failed: %v)", cause, err)
	}
	if resp.Thread.ID == "" {
		return fmt.Errorf("%w (automatic fork returned empty thread id)", cause)
	}
	if err := s.validatePermissionProfile(resp.ActivePermissionProfile); err != nil {
		return err
	}
	s.applyThreadRuntimeState(resp.Cwd, resp.Model, resp.ReasoningEffort)
	s.threadID.Store(resp.Thread.ID)
	s.stateMu.Lock()
	s.forkedFrom = sourceID
	s.stateMu.Unlock()
	slog.Info("codex app-server thread forked", "from", sourceID, "thread_id", resp.Thread.ID)
	return nil
}

// StartupWarning implements core.StartupWarner: tell the chat that it now
// writes to a fork, not the thread that is still open elsewhere.
func (s *appServerSession) StartupWarning() string {
	s.stateMu.Lock()
	from := s.forkedFrom
	s.stateMu.Unlock()
	if from == "" {
		return ""
	}
	return fmt.Sprintf("🔀 原 Codex 会话 %s 正在别处打开（占用写锁），已自动分叉出新会话 %s 继续，上下文已继承。",
		shortThreadID(from), shortThreadID(s.CurrentSessionID()))
}

// TurnActive implements core.AgentTurnActivity: a turn has started and its
// turn/completed (or failure) has not arrived yet. steer_on_new_message uses
// it to route a mid-turn message into turn/steer instead of the queue.
func (s *appServerSession) TurnActive() bool {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.currentTurn != ""
}

// SteerTurn implements core.TurnSteerer. Unlike Send it never starts a new
// turn: if the running turn already finished it reports false so the engine
// queues the message instead of racing a turn nobody is reading.
func (s *appServerSession) SteerTurn(prompt, messageID string, images []core.ImageAttachment, files []core.FileAttachment) (bool, error) {
	if !s.alive.Load() {
		return false, nil
	}
	s.stateMu.Lock()
	turnID := s.currentTurn
	s.stateMu.Unlock()
	if turnID == "" {
		return false, nil
	}
	if len(files) > 0 {
		prompt = core.AppendFileRefs(prompt, core.SaveFilesToDisk(s.workDir, messageID, files))
	}
	prompt, imagePaths, err := s.stageImages(prompt, images)
	if err != nil {
		return false, err
	}
	threadID := s.CurrentSessionID()
	if threadID == "" {
		return false, fmt.Errorf("codex app-server thread id is empty")
	}
	input := []map[string]any{{"type": "text", "text": prompt, "text_elements": []any{}}}
	for _, path := range imagePaths {
		input = append(input, map[string]any{"type": "localImage", "path": path})
	}
	if err := s.steerTurn(threadID, turnID, input); err != nil {
		return false, err
	}
	return true, nil
}

func shortThreadID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

var (
	_ core.AgentTurnActivity = (*appServerSession)(nil)
	_ core.StartupWarner     = (*appServerSession)(nil)
	_ core.TurnSteerer       = (*appServerSession)(nil)
)
