package auth

import (
	"crypto/rand"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	loginMustFinishWithin = 10 * time.Minute
	// maximumPendingLogins stops something from filling memory by opening
	// the login page over and over.
	maximumPendingLogins = 20
)

type pendingLogin struct {
	role      AccountRole
	startedAt time.Time
}

// RegisterRoutes adds the login pages to the bot's web server.
func (manager *Manager) RegisterRoutes(router *http.ServeMux) {
	router.HandleFunc("GET /auth/login/{role}", manager.handleLoginStart)
	router.HandleFunc("GET /auth/callback", manager.handleLoginCallback)
}

func (manager *Manager) redirectURL() string {
	return manager.baseURL + "/auth/callback"
}

// handleLoginStart sends the browser to Twitch's login page.
func (manager *Manager) handleLoginStart(writer http.ResponseWriter, request *http.Request) {
	role := AccountRole(request.PathValue("role"))
	scopes, roleExists := requiredScopes[role]
	if !roleExists {
		http.NotFound(writer, request)
		return
	}

	// Twitch sends this random value back to us. It proves that the callback
	// belongs to a login that was started here.
	state := rand.Text()
	manager.mutex.Lock()
	for oldState, login := range manager.pendingLogins {
		if time.Since(login.startedAt) > loginMustFinishWithin {
			delete(manager.pendingLogins, oldState)
		}
	}
	if len(manager.pendingLogins) >= maximumPendingLogins {
		manager.mutex.Unlock()
		showLoginResult(writer, http.StatusTooManyRequests, "Too many logins were started. Wait 10 minutes, then try again.")
		return
	}
	manager.pendingLogins[state] = pendingLogin{role: role, startedAt: time.Now()}
	manager.mutex.Unlock()

	query := url.Values{
		"response_type": {"code"},
		"client_id":     {manager.clientID},
		"redirect_uri":  {manager.redirectURL()},
		"scope":         {strings.Join(scopes, " ")},
		"state":         {state},
		"force_verify":  {"true"}, // Always show the page, so you can switch accounts.
	}
	http.Redirect(writer, request, manager.twitchAuthURL+"/authorize?"+query.Encode(), http.StatusFound)
}

// handleLoginCallback receives the browser after the user approved the login.
func (manager *Manager) handleLoginCallback(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()

	manager.mutex.Lock()
	login, stateIsKnown := manager.pendingLogins[query.Get("state")]
	delete(manager.pendingLogins, query.Get("state"))
	manager.mutex.Unlock()

	if !stateIsKnown || time.Since(login.startedAt) > loginMustFinishWithin {
		showLoginResult(writer, http.StatusBadRequest, "This login link has expired. Please start again.")
		return
	}
	if query.Get("code") == "" {
		showLoginResult(writer, http.StatusBadRequest, "Login was cancelled: "+query.Get("error_description"))
		return
	}

	tokens, err := manager.requestTokens(request.Context(), url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {query.Get("code")},
		"redirect_uri": {manager.redirectURL()},
	})
	if err != nil {
		log.Printf("Login failed: %v", err)
		showLoginResult(writer, http.StatusBadGateway, "Twitch did not accept the login. See the bot's log for details.")
		return
	}
	details, err := manager.fetchTokenDetails(request.Context(), tokens.AccessToken)
	if err != nil {
		log.Printf("Login failed: %v", err)
		showLoginResult(writer, http.StatusBadGateway, "Could not check the login. See the bot's log for details.")
		return
	}
	if problem := manager.findTokenProblem(login.role, details); problem != "" {
		showLoginResult(writer, http.StatusBadRequest, "Wrong login: "+problem)
		return
	}

	manager.mutex.Lock()
	manager.accounts[login.role] = savedAccount{
		UserID:       details.UserID,
		Login:        details.Login,
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(tokens.ExpiresInSeconds) * time.Second),
	}
	err = manager.saveWhileLocked()
	manager.mutex.Unlock()
	if err != nil {
		log.Printf("Could not save tokens, you may have to log in again after a restart: %v", err)
	}
	showLoginResult(writer, http.StatusOK, fmt.Sprintf("Logged in as %s (%s). You can close this tab.", details.Login, login.role))
}

func showLoginResult(writer http.ResponseWriter, statusCode int, message string) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.WriteHeader(statusCode)
	fmt.Fprintf(writer, "<!doctype html><title>Twitch bot</title><p>%s</p>", html.EscapeString(message))
}
