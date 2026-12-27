package twitchapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"twitchbot/internal/auth"
)

type fakeTokenSource struct{}

func (fakeTokenSource) AccessToken(context.Context, auth.AccountRole) (string, error) {
	return "expired", nil
}
func (fakeTokenSource) ReplaceRejectedToken(context.Context, auth.AccountRole, string) (string, error) {
	return "fresh", nil
}

func newTestClient(t *testing.T, responseBody string) *Client {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer fresh" {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(writer, responseBody)
	}))
	t.Cleanup(server.Close)
	client := NewClient("id", fakeTokenSource{})
	client.BaseURL = server.URL
	return client
}

// These tests also check that a rejected token is replaced and retried.
func TestSendChatMessage(t *testing.T) {
	client := newTestClient(t, `{"data":[{"is_sent":true,"drop_reason":null}]}`)
	if err := client.SendChatMessage(context.Background(), "1", "2", "hello", ""); err != nil {
		t.Fatal(err)
	}
	client = newTestClient(t, `{"data":[{"is_sent":false,"drop_reason":{"code":"x","message":"held by AutoMod"}}]}`)
	err := client.SendChatMessage(context.Background(), "1", "2", "hello", "")
	if err == nil || !strings.Contains(err.Error(), "held by AutoMod") {
		t.Fatalf("a dropped message gave error %v", err)
	}
}

func TestFollowedAt(t *testing.T) {
	client := newTestClient(t, `{"data":[{"followed_at":"2022-05-24T22:22:08Z"}]}`)
	followedAt, isFollowing, err := client.FollowedAt(context.Background(), "1", "2")
	if err != nil || !isFollowing || followedAt.Year() != 2022 {
		t.Fatalf("got %v, %v, %v", followedAt, isFollowing, err)
	}
	client = newTestClient(t, `{"data":[]}`)
	if _, isFollowing, err := client.FollowedAt(context.Background(), "1", "2"); err != nil || isFollowing {
		t.Fatalf("non-follower: got %v, %v", isFollowing, err)
	}
}

func TestStreamStartedAt(t *testing.T) {
	client := newTestClient(t, `{"data":[{"started_at":"2026-12-27T19:00:00Z"}]}`)
	startedAt, isLive, err := client.StreamStartedAt(context.Background(), "1")
	if err != nil || !isLive || startedAt.Hour() != 19 {
		t.Fatalf("got %v, %v, %v", startedAt, isLive, err)
	}
	client = newTestClient(t, `{"data":[]}`)
	if _, isLive, err := client.StreamStartedAt(context.Background(), "1"); err != nil || isLive {
		t.Fatalf("offline: got %v, %v", isLive, err)
	}
}
