package core

import (
	"path/filepath"
	"testing"
)

func TestOwnsSessionKeyOnlyForStoredSession(t *testing.T) {
	sm := NewSessionManager(filepath.Join(t.TempDir(), "s.json"))
	sm.GetOrCreateActive("feishu:oc_group:root:om_1")
	e := &Engine{sessions: sm}
	if !e.OwnsSessionKey("feishu:oc_group:root:om_1") {
		t.Fatal("engine should own the session it stores")
	}
	if e.OwnsSessionKey("feishu:oc_private:ou_x") {
		t.Fatal("engine must not claim a session stored by another project")
	}
	if e.OwnsSessionKey("") {
		t.Fatal("empty key must not match")
	}
}
