// Package auth logs in the broadcaster and bot accounts, and keeps their
// access tokens fresh.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// AccountRole says which of the two Twitch accounts a token belongs to.
type AccountRole string

const (
	Broadcaster AccountRole = "broadcaster"
	Bot         AccountRole = "bot"
)

// requiredScopes lists the permissions each account is asked for at login.
// If you add one, the affected account is asked to log in again.
var requiredScopes = map[AccountRole][]string{
	Broadcaster: {"user:read:chat", "channel:read:redemptions", "moderator:read:followers"},
	Bot:         {"user:write:chat"},
}

// ErrLoginRequired means there is no usable token and a human must log in.
var ErrLoginRequired = errors.New("Twitch login required")

const refreshThisLongBeforeExpiry = 5 * time.Minute

type savedAccount struct {
	UserID       string    `json:"userId"`
	Login        string    `json:"login"`
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

type Manager struct {
	clientID       string
	clientSecret   string
	baseURL        string // Address of this bot's own web server.
	tokenFilePath  string
	expectedLogins map[AccountRole]string
	httpClient     *http.Client
	twitchAuthURL  string // Replaced by a fake server in tests.

	// mutex also ensures only one token refresh happens at a time.
	mutex         sync.Mutex
	accounts      map[AccountRole]savedAccount
	pendingLogins map[string]pendingLogin // Keyed by the OAuth "state" value.
}

func NewManager(clientID, clientSecret, baseURL, tokenFilePath string, expectedLogins map[AccountRole]string) (*Manager, error) {
	manager := &Manager{
		clientID:       clientID,
		clientSecret:   clientSecret,
		baseURL:        baseURL,
		tokenFilePath:  tokenFilePath,
		expectedLogins: expectedLogins,
		httpClient:     &http.Client{Timeout: 10 * time.Second},
		twitchAuthURL:  "https://id.twitch.tv/oauth2",
		accounts:       make(map[AccountRole]savedAccount),
		pendingLogins:  make(map[string]pendingLogin),
	}

	fileContents, err := os.ReadFile(tokenFilePath)
	if errors.Is(err, os.ErrNotExist) {
		return manager, nil // First run: nobody has logged in yet.
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(fileContents, &manager.accounts); err != nil {
		return nil, fmt.Errorf("reading %s: %w", tokenFilePath, err)
	}
	return manager, nil
}

// AccessToken returns a valid token, refreshing it first if it is about to expire.
func (manager *Manager) AccessToken(ctx context.Context, role AccountRole) (string, error) {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()

	account, exists := manager.accounts[role]
	if !exists {
		return "", fmt.Errorf("%s: %w", role, ErrLoginRequired)
	}
	if time.Until(account.ExpiresAt) > refreshThisLongBeforeExpiry {
		return account.AccessToken, nil
	}
	return manager.refreshWhileLocked(ctx, role)
}

// ReplaceRejectedToken is called when Twitch refuses a token. If another
// goroutine already replaced that token, the newer one is returned as is.
func (manager *Manager) ReplaceRejectedToken(ctx context.Context, role AccountRole, rejectedToken string) (string, error) {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()

	account, exists := manager.accounts[role]
	if !exists {
		return "", fmt.Errorf("%s: %w", role, ErrLoginRequired)
	}
	if account.AccessToken != rejectedToken {
		return account.AccessToken, nil
	}
	return manager.refreshWhileLocked(ctx, role)
}

// UserID returns the numeric Twitch ID of a logged-in account.
func (manager *Manager) UserID(role AccountRole) string {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	return manager.accounts[role].UserID
}

// WaitUntilLoggedIn blocks until both accounts have a working token.
func (manager *Manager) WaitUntilLoggedIn(ctx context.Context) error {
	for _, role := range []AccountRole{Broadcaster, Bot} {
		loginLinkShown := false
		for {
			err := manager.checkToken(ctx, role)
			if err == nil {
				log.Printf("Logged in as %s (%s)", manager.expectedLogins[role], role)
				break
			}
			if !errors.Is(err, ErrLoginRequired) {
				log.Printf("Could not check the %s login, trying again: %v", role, err)
			} else if !loginLinkShown {
				manager.logLoginLink(role)
				loginLinkShown = true
			}
			if err := sleep(ctx, 2*time.Second); err != nil {
				return err
			}
		}
	}
	return nil
}

// CheckTokensEveryHour does the hourly token validation that Twitch requires.
func (manager *Manager) CheckTokensEveryHour(ctx context.Context) {
	for sleep(ctx, time.Hour) == nil {
		for _, role := range []AccountRole{Broadcaster, Bot} {
			err := manager.checkToken(ctx, role)
			if errors.Is(err, ErrLoginRequired) {
				manager.logLoginLink(role)
			} else if err != nil {
				log.Printf("Could not check the %s login: %v", role, err)
			}
		}
	}
}

// checkToken returns ErrLoginRequired if the saved login cannot be used.
func (manager *Manager) checkToken(ctx context.Context, role AccountRole) error {
	accessToken, err := manager.AccessToken(ctx, role)
	if err != nil {
		return err
	}
	details, err := manager.fetchTokenDetails(ctx, accessToken)
	if errors.Is(err, errTokenRejected) {
		if accessToken, err = manager.ReplaceRejectedToken(ctx, role, accessToken); err != nil {
			return err
		}
		details, err = manager.fetchTokenDetails(ctx, accessToken)
	}
	if err != nil {
		return err
	}
	if problem := manager.findTokenProblem(role, details); problem != "" {
		return fmt.Errorf("%s: %s: %w", role, problem, ErrLoginRequired)
	}
	return nil
}

// findTokenProblem describes why a token does not fit a role, or returns "".
func (manager *Manager) findTokenProblem(role AccountRole, details tokenDetails) string {
	if details.Login != manager.expectedLogins[role] {
		return fmt.Sprintf("logged in as %q, but config.json expects %q", details.Login, manager.expectedLogins[role])
	}
	for _, scope := range requiredScopes[role] {
		if !slices.Contains(details.Scopes, scope) {
			return fmt.Sprintf("the permission %q is missing", scope)
		}
	}
	return ""
}

func (manager *Manager) logLoginLink(role AccountRole) {
	log.Printf("ACTION NEEDED: open %s/auth/login/%s and log in as %q",
		manager.baseURL, role, manager.expectedLogins[role])
}

func (manager *Manager) refreshWhileLocked(ctx context.Context, role AccountRole) (string, error) {
	account := manager.accounts[role]
	tokens, err := manager.requestTokens(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {account.RefreshToken},
	})
	if errors.Is(err, errTokenRejected) {
		// The refresh token no longer works, for example after a password change.
		delete(manager.accounts, role)
		manager.logLoginLink(role)
		return "", errors.Join(fmt.Errorf("%s: %w", role, ErrLoginRequired), manager.saveWhileLocked())
	}
	if err != nil {
		return "", fmt.Errorf("refreshing the %s token: %w", role, err)
	}

	account.AccessToken = tokens.AccessToken
	account.RefreshToken = tokens.RefreshToken
	account.ExpiresAt = time.Now().Add(time.Duration(tokens.ExpiresInSeconds) * time.Second)
	manager.accounts[role] = account
	if err := manager.saveWhileLocked(); err != nil {
		log.Printf("Could not save tokens, you may have to log in again after a restart: %v", err)
	}
	return account.AccessToken, nil
}

// saveWhileLocked writes to a temporary file first, so a crash halfway through
// cannot damage the existing token file.
func (manager *Manager) saveWhileLocked() error {
	fileContents, err := json.MarshalIndent(manager.accounts, "", "  ")
	if err != nil {
		return err
	}
	temporaryPath := manager.tokenFilePath + ".tmp"
	if err := os.WriteFile(temporaryPath, fileContents, 0o600); err != nil {
		return err
	}
	return os.Rename(temporaryPath, manager.tokenFilePath)
}

// --- Requests to Twitch's login server ---

var errTokenRejected = errors.New("Twitch rejected the token")

type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresInSeconds int    `json:"expires_in"`
}

type tokenDetails struct {
	Login  string   `json:"login"`
	UserID string   `json:"user_id"`
	Scopes []string `json:"scopes"`
}

func (manager *Manager) requestTokens(ctx context.Context, form url.Values) (tokenResponse, error) {
	form.Set("client_id", manager.clientID)
	form.Set("client_secret", manager.clientSecret)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, manager.twitchAuthURL+"/token", strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	var tokens tokenResponse
	err = manager.sendRequest(request, &tokens)
	return tokens, err
}

func (manager *Manager) fetchTokenDetails(ctx context.Context, accessToken string) (tokenDetails, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, manager.twitchAuthURL+"/validate", nil)
	if err != nil {
		return tokenDetails{}, err
	}
	request.Header.Set("Authorization", "OAuth "+accessToken)

	var details tokenDetails
	err = manager.sendRequest(request, &details)
	return details, err
}

func (manager *Manager) sendRequest(request *http.Request, result any) error {
	response, err := manager.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		var problem struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(response.Body).Decode(&problem) // The message is only extra information.
		// A wrong client ID or secret is a config mistake, so logging in again won't help.
		isConfigMistake := strings.Contains(problem.Message, "client")
		if !isConfigMistake && (response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnauthorized) {
			return fmt.Errorf("%w: %s", errTokenRejected, problem.Message)
		}
		return fmt.Errorf("Twitch login server answered %s: %s", response.Status, problem.Message)
	}
	return json.NewDecoder(response.Body).Decode(result)
}

func sleep(ctx context.Context, duration time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(duration):
		return nil
	}
}
