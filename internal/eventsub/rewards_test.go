package eventsub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type statusError int

func (status statusError) Error() string   { return http.StatusText(int(status)) }
func (status statusError) HTTPStatus() int { return int(status) }

// flakyRewardSubscriber fails the first reward subscription with a temporary
// error, like Twitch does during an outage.
type flakyRewardSubscriber struct {
	mutex             sync.Mutex
	rewardAttempts    int
	subscribedRewards chan string
}

func (subscriber *flakyRewardSubscriber) SubscribeToEvent(_ context.Context, _, eventType, _ string, _ map[string]string) error {
	if !strings.HasPrefix(eventType, "channel.channel_points") {
		return nil
	}
	subscriber.mutex.Lock()
	defer subscriber.mutex.Unlock()
	subscriber.rewardAttempts++
	if subscriber.rewardAttempts == 1 {
		return statusError(http.StatusServiceUnavailable)
	}
	subscriber.subscribedRewards <- eventType
	return nil
}

func TestRewardsAreRetriedAndRevocationKeepsChat(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var connectionCount atomic.Int32
	sendRevocation := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, err := websocket.Accept(writer, request, nil)
		if err != nil {
			return
		}
		defer connection.CloseNow()
		connectionCount.Add(1)
		send := func(text string) { connection.Write(ctx, websocket.MessageText, []byte(text)) }

		send(welcomeMessage("only"))
		<-sendRevocation
		send(`{"metadata":{"message_type":"revocation"},"payload":{"subscription":{
			"type":"channel.channel_points_custom_reward_redemption.add","status":"authorization_revoked"}}}`)
		send(chatNotification("1", "still here"))
		<-ctx.Done()
	}))
	defer server.Close()
	defer cancel()

	subscriber := &flakyRewardSubscriber{subscribedRewards: make(chan string, 10)}
	receivedTexts := make(chan string, 10)
	client := NewClient("1", subscriber, Handlers{
		OnChatMessage: func(message ChatMessage) { receivedTexts <- message.Message.Text },
	})
	client.WebSocketURL = strings.Replace(server.URL, "http", "ws", 1)
	client.RewardRetryDelay = 50 * time.Millisecond
	go client.Run(ctx)

	for _, expectedType := range rewardEventTypes {
		select {
		case eventType := <-subscriber.subscribedRewards:
			if eventType != expectedType {
				t.Fatalf("subscribed to %q, expected %q", eventType, expectedType)
			}
		case <-ctx.Done():
			t.Fatal("the reward subscription was never retried")
		}
	}

	close(sendRevocation)
	select {
	case text := <-receivedTexts:
		if text != "still here" {
			t.Fatalf("got %q", text)
		}
	case <-ctx.Done():
		t.Fatal("chat stopped after a reward subscription was cancelled")
	}
	if count := connectionCount.Load(); count != 1 {
		t.Errorf("connected %d times, expected the connection to stay open", count)
	}
}
