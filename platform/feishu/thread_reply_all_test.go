package feishu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/chenhg5/cc-connect/core"
)

func runThreadReplyAll(t *testing.T, threadReplyAll bool) (*Platform, func(string, string, []*larkim.MentionEvent, string), chan *core.Message) {
	t.Helper()
	const appID = "cli_thread_admit"
	const appSecret = "secret-thread-admit"
	const botOpenID = "ou_bot"
	const userOpenID = "ou_user"
	const chatID = "oc_chat"
	const rootMsgID = "om_root"
	const imageKey = "img_in_thread"

	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
			w.Header().Set("Content-Type", "application/json")
			writeJSON(t, w, map[string]any{
				"code":                0,
				"msg":                 "success",
				"expire":              7200,
				"tenant_access_token": "tenant-token",
			})
		case strings.HasSuffix(r.URL.Path, "/resources/"+imageKey):
			w.Header().Set("Content-Type", "image/png")
			if _, err := w.Write(imageBytes); err != nil {
				t.Fatalf("write image: %v", err)
			}
		default:
			// Unknown calls (e.g. user/chat info lookups) return empty success
			// so dispatch can continue past optional metadata fetches.
			w.Header().Set("Content-Type", "application/json")
			writeJSON(t, w, map[string]any{"code": 0, "msg": "success", "data": map[string]any{}})
		}
	}))
	t.Cleanup(srv.Close)

	received := make(chan *core.Message, 8)
	p := &Platform{
		platformName:    "feishu",
		domain:          srv.URL,
		appID:           appID,
		appSecret:       appSecret,
		botOpenID:       botOpenID,
		threadIsolation: true,
		threadReplyAll:  threadReplyAll,
		dedup:           &core.MessageDedup{},
		client: lark.NewClient(appID, appSecret,
			lark.WithOpenBaseUrl(srv.URL),
			lark.WithHttpClient(srv.Client()),
		),
		handler: func(_ core.Platform, msg *core.Message) {
			received <- msg
		},
	}

	chatType := "group"
	senderType := "user"
	now := time.Now().UnixMilli()
	createTime := func() *string {
		s := strconv.FormatInt(now, 10)
		now++
		return &s
	}

	buildEvent := func(msgID, msgType, content string, mentions []*larkim.MentionEvent, rootID string) *larkim.P2MessageReceiveV1 {
		ev := &larkim.P2MessageReceiveV1{
			Event: &larkim.P2MessageReceiveV1Data{
				Sender: &larkim.EventSender{
					SenderId:   &larkim.UserId{OpenId: stringPtr(userOpenID)},
					SenderType: &senderType,
				},
				Message: &larkim.EventMessage{
					MessageId:   stringPtr(msgID),
					ChatId:      stringPtr(chatID),
					ChatType:    &chatType,
					MessageType: stringPtr(msgType),
					Content:     stringPtr(content),
					CreateTime:  createTime(),
					Mentions:    mentions,
				},
			},
		}
		if rootID != "" {
			ev.Event.Message.RootId = stringPtr(rootID)
			ev.Event.Message.ThreadId = stringPtr("omt_" + rootID)
		}
		return ev
	}

	botMention := []*larkim.MentionEvent{
		{
			Key:  stringPtr("@_user_1"),
			Id:   &larkim.UserId{OpenId: stringPtr(botOpenID)},
			Name: stringPtr("claude code"),
		},
	}
	send := func(msgID, text string, mentions []*larkim.MentionEvent, rootID string) {
		if err := p.onMessage(context.Background(), buildEvent(msgID, "text", `{"text":"`+text+`"}`, mentions, rootID)); err != nil {
			t.Fatalf("onMessage(%s) error = %v", msgID, err)
		}
	}
	// 开场：@机器人，激活话题
	send(rootMsgID, "@_user_1 看看这个", botMention, "")
	select {
	case <-received:
	case <-time.After(2 * time.Second):
		t.Fatal("opening @bot message was not dispatched")
	}
	_ = imageBytes
	return p, send, received
}

func expectDispatch(t *testing.T, ch chan *core.Message, want string) {
	t.Helper()
	select {
	case msg := <-ch:
		if msg.MessageID != want {
			t.Fatalf("expected %q to be dispatched, got %q", want, msg.MessageID)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("expected %q to be dispatched without @mention", want)
	}
}

func expectDrop(t *testing.T, ch chan *core.Message, what string) {
	t.Helper()
	select {
	case msg := <-ch:
		t.Fatalf("%s should be dropped, but %q was dispatched", what, msg.MessageID)
	case <-time.After(300 * time.Millisecond):
	}
}

// Local patch thread_reply_all: once the bot is @-ed in a thread, later text in
// that thread is answered without @. Other threads, messages that @ someone
// else, and the switch turned off keep the old behaviour.
func TestThreadReplyAllAdmitsFollowUpText(t *testing.T) {
	_, send, ch := runThreadReplyAll(t, true)
	send("om_follow", "为什么对应三张申请单", nil, "om_root")
	expectDispatch(t, ch, "om_follow")

	send("om_other", "别的话题的闲聊", nil, "om_other_root")
	expectDrop(t, ch, "text in a thread the bot was never @-ed in")

	other := []*larkim.MentionEvent{{Key: stringPtr("@_user_2"), Id: &larkim.UserId{OpenId: stringPtr("ou_colleague")}, Name: stringPtr("同事")}}
	send("om_to_colleague", "@_user_2 你看下", other, "om_root")
	expectDrop(t, ch, "text that @-s someone else")
}

func TestThreadReplyAllOffKeepsMentionRequired(t *testing.T) {
	_, send, ch := runThreadReplyAll(t, false)
	send("om_follow", "为什么对应三张申请单", nil, "om_root")
	expectDrop(t, ch, "follow-up text with thread_reply_all off")
}
