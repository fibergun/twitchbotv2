// Package twitchapi calls Twitch's REST API, which Twitch calls "Helix".
package twitchapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"twitchbot/internal/auth"
)

const maximumMessageLength = 500

// TokenSource supplies access tokens. *auth.Manager implements it.
type TokenSource interface {
	AccessToken(ctx context.Context, role auth.AccountRole) (string, error)
	ReplaceRejectedToken(ctx context.Context, role auth.AccountRole, rejectedToken string) (string, error)
}

type Client struct {
	BaseURL string // Replaced by a fake server in tests.

	clientID    string
	tokenSource TokenSource
	httpClient  *http.Client
}

func NewClient(clientID string, tokenSource TokenSource) *Client {
	return &Client{
		BaseURL:     "https://api.twitch.tv/helix",
		clientID:    clientID,
		tokenSource: tokenSource,
		httpClient:  &http.Client{Timeout: 10 * time.Second},
	}
}

// APIError is returned when Twitch answers with an error status, so callers can
// tell a permanent refusal (such as 403 Forbidden) from a temporary problem.
type APIError struct {
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (apiError *APIError) Error() string {
	return fmt.Sprintf("%s %s: Twitch answered %d: %s", apiError.Method, apiError.Path, apiError.StatusCode, apiError.Body)
}

// HTTPStatus lets other packages read the status without importing this one.
func (apiError *APIError) HTTPStatus() int {
	return apiError.StatusCode
}

// SendChatMessage posts a message as the bot account. Set replyToMessageID to
// reply to a specific message, or leave it empty for a normal message.
func (client *Client) SendChatMessage(ctx context.Context, broadcasterID, botID, message, replyToMessageID string) error {
	if characters := []rune(message); len(characters) > maximumMessageLength {
		message = string(characters[:maximumMessageLength])
	}
	requestBody := map[string]string{
		"broadcaster_id": broadcasterID,
		"sender_id":      botID,
		"message":        message,
	}
	if replyToMessageID != "" {
		requestBody["reply_parent_message_id"] = replyToMessageID
	}

	var response struct {
		Data []struct {
			IsSent     bool `json:"is_sent"`
			DropReason *struct {
				Message string `json:"message"`
			} `json:"drop_reason"`
		} `json:"data"`
	}
	if err := client.send(ctx, auth.Bot, http.MethodPost, "/chat/messages", nil, requestBody, &response); err != nil {
		return err
	}

	// Twitch can accept the request but still drop the message, for example
	// because of AutoMod or because it repeats the previous message.
	if len(response.Data) == 0 {
		return fmt.Errorf("Twitch did not confirm the message")
	}
	if result := response.Data[0]; !result.IsSent {
		if result.DropReason != nil {
			return fmt.Errorf("Twitch dropped the message: %s", result.DropReason.Message)
		}
		return fmt.Errorf("Twitch dropped the message without a reason")
	}
	return nil
}

// FollowedAt returns when a viewer followed the channel. The second result is
// false if the viewer does not follow it.
func (client *Client) FollowedAt(ctx context.Context, broadcasterID, viewerID string) (time.Time, bool, error) {
	query := url.Values{"broadcaster_id": {broadcasterID}, "user_id": {viewerID}}
	var response struct {
		Data []struct {
			FollowedAt time.Time `json:"followed_at"`
		} `json:"data"`
	}
	if err := client.send(ctx, auth.Broadcaster, http.MethodGet, "/channels/followers", query, nil, &response); err != nil {
		return time.Time{}, false, err
	}
	if len(response.Data) == 0 {
		return time.Time{}, false, nil
	}
	return response.Data[0].FollowedAt, true, nil
}

func (client *Client) IsStreamLive(ctx context.Context, broadcasterID string) (bool, error) {
	_, isLive, err := client.StreamStartedAt(ctx, broadcasterID)
	return isLive, err
}

// StreamStartedAt returns when the current stream started. The second result
// is false if the channel is offline.
func (client *Client) StreamStartedAt(ctx context.Context, broadcasterID string) (time.Time, bool, error) {
	var response struct {
		Data []struct {
			StartedAt time.Time `json:"started_at"`
		} `json:"data"` // Empty when the channel is offline.
	}
	query := url.Values{"user_id": {broadcasterID}}
	if err := client.send(ctx, auth.Broadcaster, http.MethodGet, "/streams", query, nil, &response); err != nil {
		return time.Time{}, false, err
	}
	if len(response.Data) == 0 {
		return time.Time{}, false, nil
	}
	return response.Data[0].StartedAt, true, nil
}

// SubscribeToEvent asks Twitch to send one type of event to a WebSocket session.
func (client *Client) SubscribeToEvent(ctx context.Context, sessionID, eventType, version string, condition map[string]string) error {
	requestBody := map[string]any{
		"type":      eventType,
		"version":   version,
		"condition": condition,
		"transport": map[string]string{"method": "websocket", "session_id": sessionID},
	}
	return client.send(ctx, auth.Broadcaster, http.MethodPost, "/eventsub/subscriptions", nil, requestBody, nil)
}

// send performs one API request. If Twitch rejects the token, it gets a new
// token and tries once more.
func (client *Client) send(ctx context.Context, role auth.AccountRole, method, path string, query url.Values, requestBody, result any) error {
	var encodedBody []byte
	if requestBody != nil {
		var err error
		if encodedBody, err = json.Marshal(requestBody); err != nil {
			return err
		}
	}

	accessToken, err := client.tokenSource.AccessToken(ctx, role)
	if err != nil {
		return err
	}
	statusCode, responseBody, err := client.sendOnce(ctx, accessToken, method, path, query, encodedBody)
	if err == nil && statusCode == http.StatusUnauthorized {
		if accessToken, err = client.tokenSource.ReplaceRejectedToken(ctx, role, accessToken); err != nil {
			return err
		}
		statusCode, responseBody, err = client.sendOnce(ctx, accessToken, method, path, query, encodedBody)
	}
	if err != nil {
		return err
	}

	if statusCode < 200 || statusCode > 299 {
		return &APIError{Method: method, Path: path, StatusCode: statusCode, Body: string(responseBody)}
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(responseBody, result)
}

func (client *Client) sendOnce(ctx context.Context, accessToken, method, path string, query url.Values, encodedBody []byte) (int, []byte, error) {
	requestURL := client.BaseURL + path
	if len(query) > 0 {
		requestURL += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, method, requestURL, bytes.NewReader(encodedBody))
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+accessToken)
	request.Header.Set("Client-Id", client.clientID)
	request.Header.Set("Content-Type", "application/json")

	response, err := client.httpClient.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	return response.StatusCode, responseBody, err
}
