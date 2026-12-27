// Package overlay serves the OBS pages and pushes live updates to them.
package overlay

import (
	"context"
	"embed"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"twitchbot/internal/config"
	"twitchbot/internal/eventsub"
)

//go:embed web
var webFiles embed.FS

const (
	waitingUpdatesPerPage = 64
	writeTimeout          = 5 * time.Second
)

// pageUpdate is what the JavaScript in the web folder receives.
type pageUpdate struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// Server keeps one channel per open page. Only that page's own goroutine
// writes to its WebSocket, so writes can never overlap.
type Server struct {
	mediaFolder string

	mutex sync.Mutex
	// pageChannels maps each page's channel to the update types it wants.
	pageChannels map[chan []byte]map[string]bool
}

func NewServer(mediaFolder string) *Server {
	return &Server{mediaFolder: mediaFolder, pageChannels: make(map[chan []byte]map[string]bool)}
}

func (server *Server) RegisterRoutes(router *http.ServeMux) {
	router.HandleFunc("GET /overlay/chat", serveWebFile("web/chat.html"))
	router.HandleFunc("GET /overlay/alerts", serveWebFile("web/alerts.html"))
	router.HandleFunc("GET /overlay/connection.js", serveWebFile("web/connection.js"))
	router.HandleFunc("GET /overlay/updates", server.handlePageConnection)
	router.Handle("GET /media/", http.StripPrefix("/media/", withoutFolderListings(http.FileServer(http.Dir(server.mediaFolder)))))
}

// withoutFolderListings serves files, but answers "not found" for a folder
// instead of listing what is in it.
func withoutFolderListings(fileServer http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "" || strings.HasSuffix(request.URL.Path, "/") {
			http.NotFound(writer, request)
			return
		}
		fileServer.ServeHTTP(writer, request)
	})
}

func serveWebFile(filePath string) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		// OBS must load the newest version after the bot is updated.
		writer.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(writer, request, webFiles, filePath)
	}
}

func (server *Server) ShowChatMessage(message eventsub.ChatMessage) {
	type fragment struct {
		Text    string `json:"text"`
		EmoteID string `json:"emoteId,omitempty"`
	}
	fragments := make([]fragment, 0, len(message.Message.Fragments))
	for _, messageFragment := range message.Message.Fragments {
		converted := fragment{Text: messageFragment.Text}
		if messageFragment.Emote != nil {
			converted.EmoteID = messageFragment.Emote.ID
		}
		fragments = append(fragments, converted)
	}
	server.broadcast("chatMessage", map[string]any{
		"messageId":   message.MessageID,
		"viewerId":    message.ChatterID,
		"viewerName":  message.ChatterName,
		"viewerColor": message.Color,
		"fragments":   fragments,
	})
}

func (server *Server) RemoveMessage(messageID string) {
	server.broadcast("removeMessage", map[string]string{"messageId": messageID})
}

func (server *Server) RemoveViewerMessages(viewerID string) {
	server.broadcast("removeViewerMessages", map[string]string{"viewerId": viewerID})
}

func (server *Server) ClearChat() {
	server.broadcast("clearChat", nil)
}

func (server *Server) ShowRewardAlert(alert config.RewardAlert, viewerName string) {
	pagesReached := server.broadcast("rewardAlert", map[string]any{
		"viewerName":      viewerName,
		"rewardTitle":     alert.RewardTitle,
		"imageUrl":        mediaURL(alert.ImageFile),
		"soundUrl":        mediaURL(alert.SoundFile),
		"durationSeconds": alert.DurationSeconds,
	})
	if pagesReached == 0 {
		log.Printf("The alert for %q was not shown: no alerts overlay is open. In OBS, untick "+
			"\"Shutdown source when not visible\" on the alerts Browser Source.", alert.RewardTitle)
	}
}

// ShowCheckIn slides in the banner of a viewer who checked in.
func (server *Server) ShowCheckIn(viewerName string, background config.Background, soundFile string, durationSeconds int) {
	pagesReached := server.broadcast("checkIn", map[string]any{
		"viewerName":      viewerName,
		"imageUrl":        mediaURL(background.ImageFile),
		"soundUrl":        mediaURL(soundFile),
		"durationSeconds": durationSeconds,
	})
	if pagesReached == 0 {
		log.Printf("The check-in banner of %s was not shown: no alerts overlay is open in OBS", viewerName)
	}
}

func mediaURL(fileName string) string {
	if fileName == "" {
		return ""
	}
	return "/media/" + url.PathEscape(fileName)
}

// broadcast returns how many open pages received the update.
func (server *Server) broadcast(updateType string, data any) int {
	encodedUpdate, err := json.Marshal(pageUpdate{Type: updateType, Data: data})
	if err != nil {
		log.Printf("Could not encode an overlay update: %v", err)
		return 0
	}

	server.mutex.Lock()
	defer server.mutex.Unlock()
	pagesReached := 0
	for pageChannel, wantedTypes := range server.pageChannels {
		if !wantedTypes[updateType] {
			continue
		}
		select {
		case pageChannel <- encodedUpdate:
			pagesReached++
		default: // This page is stuck. Skip it instead of blocking the whole bot.
		}
	}
	return pagesReached
}

// handlePageConnection runs for as long as an overlay page is open.
func (server *Server) handlePageConnection(writer http.ResponseWriter, request *http.Request) {
	// Accept refuses connections from other websites by default.
	connection, err := websocket.Accept(writer, request, nil)
	if err != nil {
		return // Accept has already sent an error response.
	}
	defer connection.CloseNow()

	// Each page lists the update types it handles, for example
	// ?types=chatMessage,clearChat
	wantedTypes := make(map[string]bool)
	for updateType := range strings.SplitSeq(request.URL.Query().Get("types"), ",") {
		wantedTypes[updateType] = true
	}

	pageChannel := make(chan []byte, waitingUpdatesPerPage)
	server.mutex.Lock()
	server.pageChannels[pageChannel] = wantedTypes
	server.mutex.Unlock()
	defer func() {
		server.mutex.Lock()
		delete(server.pageChannels, pageChannel)
		server.mutex.Unlock()
	}()

	// Pages never send anything. CloseRead cancels the context when they close.
	pageContext := connection.CloseRead(request.Context())
	for {
		select {
		case <-pageContext.Done():
			return
		case encodedUpdate := <-pageChannel:
			if err := writeWithTimeout(pageContext, connection, encodedUpdate); err != nil {
				return
			}
		}
	}
}

func writeWithTimeout(ctx context.Context, connection *websocket.Conn, encodedUpdate []byte) error {
	writeContext, cancelWrite := context.WithTimeout(ctx, writeTimeout)
	defer cancelWrite()
	return connection.Write(writeContext, websocket.MessageText, encodedUpdate)
}
