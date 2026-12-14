package core

import (
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// A sessionBackend owns one agent's local names, history, and transcript IDs.
// The project agent and its store remain the default for every new chat.
type sessionBackend struct {
	agent    Agent
	sessions *SessionManager
}

type sessionSource struct {
	sessionBackend
	create func() (Agent, error)
}

type listedSessions struct {
	agentName string
	ids       []string
}

type sessionAgentSet struct {
	// Sources are registered once before Start. Alternate agents are private
	// to a chat so a directory change in one chat cannot move another.
	sources map[string]sessionSource
	mu      sync.RWMutex
	active  map[string]sessionBackend
	listed  map[string]listedSessions
}

// AddSessionAgent registers an explicitly configured alternate local agent.
// Listing never starts a CLI process or changes the chat's active agent.
func (e *Engine) AddSessionAgent(create func() (Agent, error), storePath string) error {
	agent, err := create()
	if err != nil {
		return err
	}
	set := &e.sessionAgents
	if set.sources == nil {
		set.sources = make(map[string]sessionSource)
		set.active = make(map[string]sessionBackend)
	}
	name := agent.Name()
	source := sessionSource{sessionBackend{agent, NewSessionManager(storePath)}, create}
	source.sessions.InvalidateForAgent(name)
	set.sources[name] = source
	if e.projectState != nil {
		for key, saved := range e.projectState.chatAgents() {
			if saved.Name != name {
				continue
			}
			instance, err := create()
			if err != nil {
				return fmt.Errorf("restore %s: %w", name, err)
			}
			if wd, ok := instance.(WorkDirSwitcher); ok && saved.WorkDir != "" {
				wd.SetWorkDir(saved.WorkDir)
			}
			set.active[key] = sessionBackend{instance, source.sessions}
		}
	}
	return nil
}

func (e *Engine) chatContext(key string) (Agent, *SessionManager) {
	set := &e.sessionAgents
	set.mu.RLock()
	active, ok := set.active[key]
	set.mu.RUnlock()
	if ok {
		return active.agent, active.sessions
	}
	return e.agent, e.sessions
}

// selectChatAgent is called only after resolving and switching a real session.
// Never store the secondary agent's cwd in the primary project override.
func (e *Engine) selectChatAgent(key string, target sessionBackend) {
	set := &e.sessionAgents
	if len(set.sources) == 0 {
		return
	}
	var saved chatAgentState
	set.mu.Lock()
	previous := set.active[key]
	if target.sessions == e.sessions {
		delete(set.active, key)
	} else {
		set.active[key] = target
		saved.Name = target.agent.Name()
		if wd, ok := target.agent.(WorkDirSwitcher); ok {
			saved.WorkDir = wd.GetWorkDir()
		}
	}
	delete(set.listed, key)
	if e.projectState != nil {
		e.projectState.setChatAgent(key, saved)
	}
	set.mu.Unlock()
	if previous.agent != nil && previous.agent != target.agent {
		if err := previous.agent.Stop(); err != nil {
			slog.Warn("stop previous chat agent", "agent", previous.agent.Name(), "error", err)
		}
	}
}

func (set *sessionAgentSet) stop() []error {
	set.mu.RLock()
	defer set.mu.RUnlock()
	var errs []error
	stop := func(a Agent) {
		if err := a.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("stop session agent %s: %w", a.Name(), err))
		}
	}
	for _, entry := range set.active {
		stop(entry.agent)
	}
	for _, source := range set.sources {
		stop(source.agent)
	}
	return errs
}

func sessionAgentLabel(agent Agent) string {
	if info, ok := agent.(AgentDoctorInfo); ok && info.CLIDisplayName() != "" {
		return info.CLIDisplayName()
	}
	return agent.Name()
}

func matchesSessionAgent(agent Agent, name string) bool {
	return strings.EqualFold(agent.Name(), name) || strings.EqualFold(sessionAgentLabel(agent), name)
}

// Never pass a chat argument to CreateAgent. Resolve only configured sources.
// Workspace-specific stores cannot cross over to a project-level store.
func (e *Engine) sessionSourceFor(current sessionBackend, name string) (sessionBackend, error) {
	if name == "" || matchesSessionAgent(current.agent, name) {
		return current, nil
	}
	choices := []string{"-" + strings.ToLower(sessionAgentLabel(current.agent))}
	if !e.multiWorkspace && (current.sessions == e.sessions || e.sessionAgents.sources[current.agent.Name()].sessions == current.sessions) {
		if matchesSessionAgent(e.agent, name) {
			return sessionBackend{e.agent, e.sessions}, nil
		}
		if current.sessions != e.sessions {
			choices = append(choices, "-"+strings.ToLower(sessionAgentLabel(e.agent)))
		}
		for _, source := range e.sessionAgents.sources {
			if matchesSessionAgent(source.agent, name) {
				return source.sessionBackend, nil
			}
			if source.agent.Name() != current.agent.Name() {
				choices = append(choices, "-"+strings.ToLower(sessionAgentLabel(source.agent)))
			}
		}
	}
	sort.Strings(choices)
	return sessionBackend{}, fmt.Errorf("%s", e.i18n.Tf(MsgListAgentUnavailable, name, strings.Join(choices, ", ")))
}

// Remember IDs, not summaries or mutable list positions. Recheck them against
// the visible sessions at switch time in case a transcript was moved/deleted.
func (e *Engine) rememberList(key string, source sessionBackend, rows []AgentSessionInfo) {
	set := &e.sessionAgents
	if len(set.sources) == 0 || e.multiWorkspace {
		return
	}
	snap := listedSessions{agentName: source.agent.Name(), ids: make([]string, len(rows))}
	for i, row := range rows {
		snap.ids[i] = row.ID
	}
	set.mu.Lock()
	defer set.mu.Unlock()
	if set.listed == nil {
		set.listed = make(map[string]listedSessions)
	}
	set.listed[key] = snap
}

func (set *sessionAgentSet) lastList(key string) listedSessions {
	set.mu.RLock()
	defer set.mu.RUnlock()
	return set.listed[key]
}

func (set *sessionAgentSet) clearList(key string) {
	set.mu.Lock()
	delete(set.listed, key)
	set.mu.Unlock()
}

type listRequest struct {
	name string
	page int
}

func parseListRequest(args []string) (listRequest, bool) {
	r := listRequest{}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			if r.name != "" || len(arg) == 1 {
				return listRequest{}, false
			}
			r.name = strings.ToLower(arg[1:])
			continue
		}
		n, err := strconv.Atoi(arg)
		if err != nil || n < 1 || r.page != 0 {
			return listRequest{}, false
		}
		r.page = n
	}
	if r.page == 0 {
		r.page = 1
	}
	return r, true
}

func (r listRequest) flag() string {
	if r.name == "" {
		return ""
	}
	return " -" + r.name
}

func (e *Engine) listPageHint(r listRequest, total int) string {
	return strings.Replace(e.i18n.Tf(MsgListPageHint, r.page, total), "/list ", "/list"+r.flag()+" ", 1)
}
