package core

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type ToolOutputSender interface {
	SendToolOutput(name, output string) error
}

type toolDelivery struct {
	Project    string `json:"project"`
	SessionKey string `json:"session_key"`
	SessionID  string `json:"session_id"`
	ThreadID   string `json:"thread_id"`
	ReceiptID  string `json:"receipt_id"`
	receipt    string
	Name       string `json:"name"`
	Output     string `json:"output"`
	started    chan error
}

func (server *APIServer) handleToolOutput(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var delivery toolDelivery
	body := http.MaxBytesReader(writer, request.Body, 128<<10)
	if err := json.NewDecoder(body).Decode(&delivery); err != nil || delivery.Project == "" || delivery.SessionKey == "" ||
		delivery.SessionID == "" || strings.TrimSpace(delivery.Name) == "" || strings.TrimSpace(delivery.Output) == "" {
		http.Error(writer, "invalid tool output", http.StatusBadRequest)
		return
	}
	if delivery.ReceiptID != "" {
		if _, err := hex.DecodeString(delivery.ReceiptID); err != nil || len(delivery.ReceiptID) != 64 {
			http.Error(writer, "invalid receipt id", http.StatusBadRequest)
			return
		}
		delivery.receipt = filepath.Join(filepath.Dir(server.socketPath), "tool-receipts", delivery.ReceiptID)
	}
	server.mu.RLock()
	engine := server.engines[delivery.Project]
	server.mu.RUnlock()
	if engine == nil || engine.sessions.ActiveSessionID(delivery.SessionKey) != delivery.SessionID {
		http.Error(writer, "original session is no longer active", http.StatusGone)
		return
	}
	session := engine.sessions.FindByID(delivery.SessionID)
	if session == nil {
		http.Error(writer, "session unavailable", http.StatusGone)
		return
	}
	generation, locked := session.TryLock()
	if !locked {
		http.Error(writer, "busy", http.StatusConflict)
		return
	}
	if delivery.receipt != "" {
		if _, err := os.Stat(delivery.receipt); err == nil {
			session.Unlock(generation)
			apiJSON(writer, http.StatusOK, map[string]string{"status": "sent"})
			return
		}
	}
	if engine.sessions.ActiveSessionID(delivery.SessionKey) != session.ID ||
		(delivery.ThreadID != "" && delivery.ThreadID != session.GetAgentSessionID()) {
		session.Unlock(generation)
		http.Error(writer, "session changed", http.StatusGone)
		return
	}
	_, platform, replyCtx, err := engine.resolveOutboundSessionTarget(delivery.SessionKey, false)
	if err != nil {
		session.Unlock(generation)
		slog.Warn("tool output target unavailable", "error", err)
		http.Error(writer, "target unavailable", http.StatusServiceUnavailable)
		return
	}
	delivery.started = make(chan error, 1)
	message := &Message{SessionKey: delivery.SessionKey, Platform: platform.Name(), ReplyCtx: replyCtx, toolOutput: &delivery}
	go engine.processInteractiveMessage(platform, message, session, generation)
	select {
	case err := <-delivery.started:
		if errors.Is(err, ErrNotSupported) {
			http.Error(writer, "tool output unsupported", http.StatusNotImplemented)
		} else if err != nil {
			slog.Warn("agent tool output failed", "session", session.ID, "error", err)
			http.Error(writer, "agent did not confirm start", http.StatusBadGateway)
		} else {
			apiJSON(writer, http.StatusOK, map[string]string{"status": "accepted"})
		}
	case <-request.Context().Done():
	case <-engine.ctx.Done():
		http.Error(writer, "engine stopped", http.StatusBadGateway)
	}
}

func (delivery *toolDelivery) recordSent() {
	if delivery.receipt == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(delivery.receipt), 0700); err != nil {
		slog.Warn("cannot create tool receipt directory", "error", err)
		return
	}
	if err := os.WriteFile(delivery.receipt, nil, 0600); err != nil {
		slog.Warn("cannot record tool delivery", "error", err)
	}
}

func (delivery *toolDelivery) send(agent AgentSession) error {
	sender, supported := agent.(ToolOutputSender)
	if !supported {
		return ErrNotSupported
	}
	if delivery.ThreadID != "" && agent.CurrentSessionID() != delivery.ThreadID {
		return fmt.Errorf("agent thread changed before tool delivery")
	}
	return sender.SendToolOutput(delivery.Name, delivery.Output)
}
