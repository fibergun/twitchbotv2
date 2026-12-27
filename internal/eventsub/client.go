// Package eventsub receives live events, such as chat messages and reward
// redemptions, over Twitch's EventSub WebSocket.
package eventsub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	maximumMessageBytes     = 1 << 20
	welcomeTimeout          = 10 * time.Second
	extraKeepaliveTime      = 5 * time.Second
	oldConnectionDrainTime  = 2 * time.Second
	shortestReconnectDelay  = time.Second
	longestReconnectDelay   = time.Minute
	rememberedMessageCount  = 1000
	firstRewardRetryDelay   = 30 * time.Second
	longestRewardRetryDelay = 10 * time.Minute
)

// Channel points only exist for Affiliates and Partners, so these
// subscriptions are optional: the bot keeps working without them.
var rewardEventTypes = []string{
	"channel.channel_points_custom_reward_redemption.add",
	"channel.channel_points_custom_reward_redemption.update",
}

// Handlers holds the function to call for each kind of event. They run one
// after another, so start a goroutine for anything slow.
type Handlers struct {
	OnChatMessage           func(ChatMessage)
	OnRewardRedemption      func(RewardRedemption) // A viewer redeemed a reward.
	OnRewardStatusChanged   func(RewardRedemption) // You fulfilled or rejected a redemption.
	OnMessageDeleted        func(MessageDeleted)
	OnViewerMessagesCleared func(ViewerMessagesCleared)
	OnChatCleared           func()
}

// Subscriber creates subscriptions. *twitchapi.Client implements it.
type Subscriber interface {
	SubscribeToEvent(ctx context.Context, sessionID, eventType, version string, condition map[string]string) error
}

type Client struct {
	WebSocketURL     string        // Replaced by a fake server in tests.
	RewardRetryDelay time.Duration // Shortened in tests.

	broadcasterID string
	subscriber    Subscriber
	handlers      Handlers

	// Twitch may deliver an event twice, so recent message IDs are remembered.
	seenMessageIDs     map[string]bool
	seenMessageIDOrder []string
}

func NewClient(broadcasterID string, subscriber Subscriber, handlers Handlers) *Client {
	return &Client{
		WebSocketURL:     "wss://eventsub.wss.twitch.tv/ws",
		RewardRetryDelay: firstRewardRetryDelay,
		broadcasterID:    broadcasterID,
		subscriber:       subscriber,
		handlers:         handlers,
		seenMessageIDs:   make(map[string]bool),
	}
}

// socketMessage is the outer layer of everything Twitch sends us.
type socketMessage struct {
	Metadata struct {
		MessageID        string `json:"message_id"`
		MessageType      string `json:"message_type"`
		SubscriptionType string `json:"subscription_type"`
	} `json:"metadata"`
	Payload struct {
		Session struct {
			ID                      string `json:"id"`
			KeepaliveTimeoutSeconds int    `json:"keepalive_timeout_seconds"`
			ReconnectURL            string `json:"reconnect_url"`
		} `json:"session"`
		Subscription struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"subscription"`
		Event json.RawMessage `json:"event"`
	} `json:"payload"`
}

type session struct {
	connection       *websocket.Conn
	id               string
	keepaliveTimeout time.Duration
}

// Run stays connected until ctx is cancelled, reconnecting whenever needed.
func (client *Client) Run(ctx context.Context) {
	reconnectDelay := shortestReconnectDelay
	for {
		connectedAt := time.Now()
		err := client.connectAndListen(ctx)
		if ctx.Err() != nil {
			return
		}

		if time.Since(connectedAt) > longestReconnectDelay {
			reconnectDelay = shortestReconnectDelay // That connection was healthy.
		}
		log.Printf("Lost connection to Twitch, reconnecting in %s: %v", reconnectDelay, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(reconnectDelay):
		}
		reconnectDelay = min(reconnectDelay*2, longestReconnectDelay)
	}
}

func (client *Client) connectAndListen(ctx context.Context) error {
	currentSession, err := client.openSession(ctx, client.WebSocketURL)
	if err != nil {
		return err
	}
	// The closure makes sure we close whichever session is current by then.
	defer func() { currentSession.connection.CloseNow() }()

	// A server move can change the session ID, and the reward retry below
	// must always use the current one.
	var currentSessionID atomic.Value
	currentSessionID.Store(currentSession.id)

	if err := client.subscribeToChat(ctx, currentSession.id); err != nil {
		return err
	}
	// If the rewards cannot be subscribed to right now, keep trying in the
	// background for as long as this connection lasts.
	if !client.trySubscribingToRewards(ctx, currentSession.id) {
		rewardContext, stopRewardRetries := context.WithCancel(ctx)
		var rewardRetries sync.WaitGroup
		rewardRetries.Go(func() {
			client.keepTryingRewards(rewardContext, func() string { return currentSessionID.Load().(string) })
		})
		defer rewardRetries.Wait()
		defer stopRewardRetries()
	}
	log.Print("Connected to Twitch, listening for events")

	for {
		// Twitch sends a keepalive when nothing else happens. Total silence
		// means the connection is dead.
		message, err := readMessage(ctx, currentSession.connection, currentSession.keepaliveTimeout)
		if err != nil {
			return err
		}

		switch message.Metadata.MessageType {
		case "notification":
			client.handleNotification(message)
		case "revocation":
			subscription := message.Payload.Subscription
			if slices.Contains(rewardEventTypes, subscription.Type) {
				// Chat still works, so there is no reason to disconnect.
				log.Printf("Reward alerts are off: Twitch cancelled the subscription %s: %s", subscription.Type, subscription.Status)
				continue
			}
			return fmt.Errorf("Twitch cancelled the subscription %s: %s", subscription.Type, subscription.Status)
		case "session_reconnect":
			// Twitch moves us to another server. Existing subscriptions move along.
			newSession, err := client.openSession(ctx, message.Payload.Session.ReconnectURL)
			if err != nil {
				return err
			}
			client.drainAndClose(ctx, currentSession)
			currentSession = newSession
			currentSessionID.Store(currentSession.id)
		}
	}
}

// openSession connects and waits for Twitch's welcome message.
func (client *Client) openSession(ctx context.Context, webSocketURL string) (session, error) {
	dialContext, cancelDial := context.WithTimeout(ctx, welcomeTimeout)
	defer cancelDial()
	connection, _, err := websocket.Dial(dialContext, webSocketURL, nil)
	if err != nil {
		return session{}, err
	}
	connection.SetReadLimit(maximumMessageBytes)

	welcome, err := readMessage(ctx, connection, welcomeTimeout)
	if err == nil && welcome.Metadata.MessageType != "session_welcome" {
		err = fmt.Errorf("expected a welcome message, got %q", welcome.Metadata.MessageType)
	}
	if err != nil {
		connection.CloseNow()
		return session{}, err
	}
	return session{
		connection:       connection,
		id:               welcome.Payload.Session.ID,
		keepaliveTimeout: time.Duration(welcome.Payload.Session.KeepaliveTimeoutSeconds)*time.Second + extraKeepaliveTime,
	}, nil
}

// drainAndClose handles events that were still on their way over the old
// connection, so nothing is lost during a server move.
func (client *Client) drainAndClose(ctx context.Context, oldSession session) {
	defer oldSession.connection.CloseNow()
	drainContext, cancelDrain := context.WithTimeout(ctx, oldConnectionDrainTime)
	defer cancelDrain()
	for {
		message, err := readMessage(drainContext, oldSession.connection, oldConnectionDrainTime)
		if err != nil {
			return
		}
		if message.Metadata.MessageType == "notification" {
			client.handleNotification(message)
		}
	}
}

// subscribeToChat must finish its first subscription within 10 seconds of
// the welcome message, otherwise Twitch closes the connection.
func (client *Client) subscribeToChat(ctx context.Context, sessionID string) error {
	// Chat is read as the broadcaster, because one WebSocket may only contain
	// subscriptions made by a single account.
	chatCondition := map[string]string{
		"broadcaster_user_id": client.broadcasterID,
		"user_id":             client.broadcasterID,
	}
	chatEventTypes := []string{
		"channel.chat.message",
		"channel.chat.message_delete",
		"channel.chat.clear_user_messages",
		"channel.chat.clear",
	}
	for _, eventType := range chatEventTypes {
		if err := client.subscriber.SubscribeToEvent(ctx, sessionID, eventType, "1", chatCondition); err != nil {
			return fmt.Errorf("subscribing to %s: %w", eventType, err)
		}
	}
	return nil
}

// trySubscribingToRewards returns false if it is worth trying again later,
// for example after a network error or while a login is needed.
func (client *Client) trySubscribingToRewards(ctx context.Context, sessionID string) bool {
	rewardCondition := map[string]string{"broadcaster_user_id": client.broadcasterID}
	for _, eventType := range rewardEventTypes {
		err := client.subscriber.SubscribeToEvent(ctx, sessionID, eventType, "1", rewardCondition)
		switch statusCode := httpStatusOf(err); {
		case err == nil, statusCode == http.StatusConflict: // Conflict: an earlier attempt already made it.
			continue
		case statusCode == http.StatusForbidden:
			log.Printf("Reward alerts are off: channel points need Affiliate or Partner status (%v)", err)
			return true
		case statusCode == http.StatusBadRequest:
			log.Printf("Reward alerts are off: Twitch refused the subscription: %v", err)
			return true
		default:
			if ctx.Err() == nil {
				log.Printf("Could not turn on reward alerts yet, will try again: %v", err)
			}
			return false
		}
	}
	return true
}

func (client *Client) keepTryingRewards(ctx context.Context, currentSessionID func() string) {
	retryDelay := client.RewardRetryDelay
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
		if client.trySubscribingToRewards(ctx, currentSessionID()) {
			log.Print("Reward alerts are on")
			return
		}
		retryDelay = min(retryDelay*2, longestRewardRetryDelay)
	}
}

// httpStatusOf returns the HTTP status in a *twitchapi.APIError, or 0.
func httpStatusOf(err error) int {
	var withStatus interface{ HTTPStatus() int }
	if errors.As(err, &withStatus) {
		return withStatus.HTTPStatus()
	}
	return 0
}

func (client *Client) handleNotification(message socketMessage) {
	if client.wasAlreadySeen(message.Metadata.MessageID) {
		return
	}

	var err error
	switch message.Metadata.SubscriptionType {
	case "channel.chat.message":
		err = decodeAndHandle(message.Payload.Event, client.handlers.OnChatMessage)
	case "channel.channel_points_custom_reward_redemption.add":
		err = decodeAndHandle(message.Payload.Event, client.handlers.OnRewardRedemption)
	case "channel.channel_points_custom_reward_redemption.update":
		err = decodeAndHandle(message.Payload.Event, client.handlers.OnRewardStatusChanged)
	case "channel.chat.message_delete":
		err = decodeAndHandle(message.Payload.Event, client.handlers.OnMessageDeleted)
	case "channel.chat.clear_user_messages":
		err = decodeAndHandle(message.Payload.Event, client.handlers.OnViewerMessagesCleared)
	case "channel.chat.clear":
		if client.handlers.OnChatCleared != nil {
			client.handlers.OnChatCleared()
		}
	}
	if err != nil {
		log.Printf("Could not read a %s event: %v", message.Metadata.SubscriptionType, err)
	}
}

func decodeAndHandle[EventType any](eventJSON json.RawMessage, handler func(EventType)) error {
	if handler == nil {
		return nil
	}
	var event EventType
	if err := json.Unmarshal(eventJSON, &event); err != nil {
		return err
	}
	handler(event)
	return nil
}

// wasAlreadySeen remembers the ID and forgets the oldest one when full.
func (client *Client) wasAlreadySeen(messageID string) bool {
	if client.seenMessageIDs[messageID] {
		return true
	}
	client.seenMessageIDs[messageID] = true
	client.seenMessageIDOrder = append(client.seenMessageIDOrder, messageID)
	if len(client.seenMessageIDOrder) > rememberedMessageCount {
		delete(client.seenMessageIDs, client.seenMessageIDOrder[0])
		client.seenMessageIDOrder = client.seenMessageIDOrder[1:]
	}
	return false
}

func readMessage(ctx context.Context, connection *websocket.Conn, timeout time.Duration) (socketMessage, error) {
	readContext, cancelRead := context.WithTimeout(ctx, timeout)
	defer cancelRead()

	var message socketMessage
	err := wsjson.Read(readContext, connection, &message)
	if err != nil && errors.Is(readContext.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("nothing received for %s", timeout)
	}
	return message, err
}
