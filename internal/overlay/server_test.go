package overlay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"twitchbot/internal/config"
	"twitchbot/internal/eventsub"
)

func startTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	mediaFolder := t.TempDir()
	if err := os.WriteFile(filepath.Join(mediaFolder, "sound.wav"), []byte("RIFF"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := NewServer(mediaFolder)
	router := http.NewServeMux()
	server.RegisterRoutes(router)
	testServer := httptest.NewServer(router)
	t.Cleanup(testServer.Close)
	return server, testServer
}

// connectPage opens the updates WebSocket like an overlay page does, and
// waits until the server has registered it.
func connectPage(t *testing.T, ctx context.Context, server *Server, testServer *httptest.Server, types string) *websocket.Conn {
	t.Helper()
	pagesBefore := countPages(server)
	address := strings.Replace(testServer.URL, "http", "ws", 1) + "/overlay/updates?types=" + types
	connection, _, err := websocket.Dial(ctx, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.CloseNow() })
	for countPages(server) == pagesBefore {
		time.Sleep(5 * time.Millisecond)
	}
	return connection
}

func countPages(server *Server) int {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return len(server.pageChannels)
}

func readUpdateType(t *testing.T, ctx context.Context, connection *websocket.Conn) string {
	t.Helper()
	_, data, err := connection.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var update pageUpdate
	if err := json.Unmarshal(data, &update); err != nil {
		t.Fatal(err)
	}
	return update.Type
}

func TestPagesOnlyGetTheirUpdates(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server, testServer := startTestServer(t)

	chatPage := connectPage(t, ctx, server, testServer, "chatMessage,clearChat")
	alert := config.RewardAlert{RewardTitle: "Hydrate", DurationSeconds: 1}
	if pagesReached := server.broadcast("rewardAlert", alert); pagesReached != 0 {
		t.Fatalf("the alert reached %d pages, but only a chat page is open", pagesReached)
	}

	alertsPage := connectPage(t, ctx, server, testServer, "rewardAlert")
	server.ShowChatMessage(eventsub.ChatMessage{MessageID: "1"})
	server.ShowRewardAlert(alert, "Sam")

	if updateType := readUpdateType(t, ctx, chatPage); updateType != "chatMessage" {
		t.Errorf("the chat page got %q", updateType)
	}
	if updateType := readUpdateType(t, ctx, alertsPage); updateType != "rewardAlert" {
		t.Errorf("the alerts page got %q", updateType)
	}
}

func TestCheckInReachesTheAlertsPage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server, testServer := startTestServer(t)
	alertsPage := connectPage(t, ctx, server, testServer, "rewardAlert,checkIn")

	server.ShowCheckIn("Sam", config.Background{ImageFile: "red.png"}, "sound.wav", 5)
	_, data, err := alertsPage.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, expectedPart := range []string{`"type":"checkIn"`, `"viewerName":"Sam"`, `"/media/red.png"`, `"/media/sound.wav"`} {
		if !strings.Contains(string(data), expectedPart) {
			t.Errorf("%s is missing in %s", expectedPart, data)
		}
	}
}

func TestMediaFolderIsNotListed(t *testing.T) {
	_, testServer := startTestServer(t)
	for path, expectedStatus := range map[string]int{
		"/media/":          http.StatusNotFound,
		"/media/sound.wav": http.StatusOK,
		"/media/../go.mod": http.StatusNotFound,
	} {
		response, err := http.Get(testServer.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != expectedStatus {
			t.Errorf("%s: got status %d, expected %d", path, response.StatusCode, expectedStatus)
		}
	}
}
