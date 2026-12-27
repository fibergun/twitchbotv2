package eventsub

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type fakeSubscriber struct{ sessionIDs chan string }

func (subscriber fakeSubscriber) SubscribeToEvent(_ context.Context, sessionID, _, _ string, _ map[string]string) error {
	subscriber.sessionIDs <- sessionID
	return nil
}

func welcomeMessage(sessionID string) string {
	return fmt.Sprintf(`{"metadata":{"message_type":"session_welcome"},"payload":{"session":{"id":%q,"keepalive_timeout_seconds":10}}}`, sessionID)
}

func chatNotification(messageID, text string) string {
	return fmt.Sprintf(`{"metadata":{"message_id":%q,"message_type":"notification","subscription_type":"channel.chat.message"},
		"payload":{"event":{"chatter_user_id":"7","source_broadcaster_user_id":null,"message":{"text":%q,"fragments":[{"type":"text","text":%q,"emote":null}]}}}}`,
		messageID, text, text)
}

// The fake server sends a duplicate, then moves the client to a second address
// while one last event is still on its way over the old connection.
func TestDuplicatesAndServerMove(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var server *httptest.Server
	newConnectionOpened := make(chan struct{})
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, err := websocket.Accept(writer, request, nil)
		if err != nil {
			return
		}
		defer connection.CloseNow()
		send := func(text string) { connection.Write(ctx, websocket.MessageText, []byte(text)) }

		if request.URL.Path == "/second" {
			send(welcomeMessage("second"))
			close(newConnectionOpened)
			send(chatNotification("3", "after move"))
			<-ctx.Done()
			return
		}
		send(welcomeMessage("first"))
		send(chatNotification("1", "hello"))
		send(chatNotification("1", "hello"))
		send(fmt.Sprintf(`{"metadata":{"message_type":"session_reconnect"},"payload":{"session":{"reconnect_url":%q}}}`,
			strings.Replace(server.URL, "http", "ws", 1)+"/second"))
		<-newConnectionOpened
		send(chatNotification("2", "during move"))
		<-ctx.Done()
	}))
	defer server.Close()
	defer cancel()

	subscriber := fakeSubscriber{sessionIDs: make(chan string, 100)}
	receivedTexts := make(chan string, 100)
	client := NewClient("1", subscriber, Handlers{
		OnChatMessage: func(message ChatMessage) { receivedTexts <- message.Message.Text },
	})
	client.WebSocketURL = strings.Replace(server.URL, "http", "ws", 1)
	go client.Run(ctx)

	for _, expectedText := range []string{"hello", "during move", "after move"} {
		select {
		case text := <-receivedTexts:
			if text != expectedText {
				t.Fatalf("got %q, expected %q", text, expectedText)
			}
		case <-ctx.Done():
			t.Fatalf("never received %q", expectedText)
		}
	}
	close(subscriber.sessionIDs)
	for sessionID := range subscriber.sessionIDs {
		if sessionID != "first" {
			t.Errorf("subscribed again on session %q after the move", sessionID)
		}
	}
}
