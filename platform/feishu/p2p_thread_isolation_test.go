package feishu

import (
	"testing"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// Local patch 0004: in a p2p chat, a message inside a topic (thread_id and
// root_id set) gets a root-scoped session and the bot replies in that topic;
// top-level and plain-reply p2p messages keep the chat:user main session.
func TestP2PThreadIsolation(t *testing.T) {
	p2p := "p2p"
	cases := []struct {
		name                        string
		isolation                   bool
		messageID, rootID, threadID string
		want                        string
	}{
		{"top-level message", true, "om_top", "", "", "feishu:oc_dm:ou_user"},
		{"plain reply without thread", true, "om_reply", "om_top", "", "feishu:oc_dm:ou_user"},
		{"message inside a topic", true, "om_in", "om_root", "omt_1", "feishu:oc_dm:root:om_root"},
		{"topic message with isolation off", false, "om_in", "om_root", "omt_1", "feishu:oc_dm:ou_user"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &Platform{platformName: "feishu", threadIsolation: c.isolation}
			msg := &larkim.EventMessage{MessageId: strPtr(c.messageID), ChatType: &p2p}
			if c.rootID != "" {
				msg.RootId = strPtr(c.rootID)
			}
			if c.threadID != "" {
				msg.ThreadId = strPtr(c.threadID)
			}
			key := p.makeSessionKey(msg, "oc_dm", "ou_user")
			if key != c.want {
				t.Fatalf("makeSessionKey = %q, want %q", key, c.want)
			}
			inThread := p.shouldReplyInThread(replyContext{messageID: c.messageID, chatID: "oc_dm", sessionKey: key})
			if wantThread := c.want != "feishu:oc_dm:ou_user"; inThread != wantThread {
				t.Fatalf("shouldReplyInThread = %v, want %v", inThread, wantThread)
			}
		})
	}
}
