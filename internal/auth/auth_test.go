package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"
)

// newTestManager uses a fake Twitch login server that always logs in as actualLogin.
func newTestManager(t *testing.T, actualLogin string) *Manager {
	fakeTwitch := http.NewServeMux()
	fakeTwitch.HandleFunc("POST /token", func(writer http.ResponseWriter, request *http.Request) {
		if request.FormValue("refresh_token") == "revoked" {
			writer.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(writer, `{"message":"Invalid refresh token"}`)
			return
		}
		fmt.Fprint(writer, `{"access_token":"new-access","refresh_token":"new-refresh","expires_in":14400}`)
	})
	fakeTwitch.HandleFunc("GET /validate", func(writer http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(writer).Encode(map[string]any{
			"login": actualLogin, "user_id": "42", "scopes": requiredScopes[Bot],
		})
	})
	server := httptest.NewServer(fakeTwitch)
	t.Cleanup(server.Close)

	manager, err := NewManager("id", "secret", "http://localhost:8080",
		filepath.Join(t.TempDir(), "tokens.json"), map[AccountRole]string{Bot: "mybot"})
	if err != nil {
		t.Fatal(err)
	}
	manager.twitchAuthURL = server.URL
	return manager
}

// logIn walks through the login like a browser and returns the final status code.
func logIn(t *testing.T, manager *Manager) int {
	router := http.NewServeMux()
	manager.RegisterRoutes(router)

	startResponse := httptest.NewRecorder()
	router.ServeHTTP(startResponse, httptest.NewRequest("GET", "/auth/login/bot", nil))
	twitchURL, err := url.Parse(startResponse.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}

	callbackResponse := httptest.NewRecorder()
	state := twitchURL.Query().Get("state")
	router.ServeHTTP(callbackResponse, httptest.NewRequest("GET", "/auth/callback?code=abc&state="+state, nil))
	return callbackResponse.Code
}

func TestLoginIsSaved(t *testing.T) {
	manager := newTestManager(t, "mybot")
	if statusCode := logIn(t, manager); statusCode != http.StatusOK {
		t.Fatalf("login answered %d", statusCode)
	}
	reloaded, err := NewManager("id", "secret", "", manager.tokenFilePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := reloaded.AccessToken(context.Background(), Bot); token != "new-access" || err != nil {
		t.Fatalf("got token %q, error %v", token, err)
	}
}

func TestWrongAccountAndUnknownStateAreRefused(t *testing.T) {
	manager := newTestManager(t, "somebody_else")
	if statusCode := logIn(t, manager); statusCode != http.StatusBadRequest {
		t.Errorf("wrong account: got status %d", statusCode)
	}
	response := httptest.NewRecorder()
	manager.handleLoginCallback(response, httptest.NewRequest("GET", "/auth/callback?code=abc&state=forged", nil))
	if response.Code != http.StatusBadRequest {
		t.Errorf("forged state: got status %d", response.Code)
	}
	if len(manager.accounts) != 0 {
		t.Error("a refused login was saved")
	}
}

func TestExpiredTokenIsRefreshed(t *testing.T) {
	manager := newTestManager(t, "mybot")
	manager.accounts[Bot] = savedAccount{AccessToken: "old", RefreshToken: "good", ExpiresAt: time.Now()}
	if token, err := manager.AccessToken(context.Background(), Bot); token != "new-access" || err != nil {
		t.Fatalf("got token %q, error %v", token, err)
	}
	if manager.accounts[Bot].RefreshToken != "new-refresh" {
		t.Error("the new refresh token was not kept")
	}
}

func TestRevokedRefreshTokenAsksForLogin(t *testing.T) {
	manager := newTestManager(t, "mybot")
	manager.accounts[Bot] = savedAccount{AccessToken: "old", RefreshToken: "revoked", ExpiresAt: time.Now()}
	if _, err := manager.AccessToken(context.Background(), Bot); !errors.Is(err, ErrLoginRequired) {
		t.Fatalf("got error %v, expected ErrLoginRequired", err)
	}
}

func TestTooManyPendingLoginsAreRefused(t *testing.T) {
	manager := newTestManager(t, "mybot")
	router := http.NewServeMux()
	manager.RegisterRoutes(router)

	for attempt := range maximumPendingLogins + 1 {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest("GET", "/auth/login/bot", nil))
		expectedStatus := http.StatusFound
		if attempt == maximumPendingLogins {
			expectedStatus = http.StatusTooManyRequests
		}
		if response.Code != expectedStatus {
			t.Fatalf("login %d: got status %d, expected %d", attempt+1, response.Code, expectedStatus)
		}
	}
}
