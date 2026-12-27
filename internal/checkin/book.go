package checkin

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"twitchbot/internal/config"
)

// longestStreamBreak is how long the stream can be offline and still count as
// the same stream, so a dropped connection does not allow a second check-in.
const longestStreamBreak = 30 * time.Minute

// Book keeps track of who checked in, and of everyone's points and backgrounds.
type Book struct {
	filePath string
	settings config.CheckIn

	mutex sync.Mutex
	data  savedData
}

// OpenBook loads the saved check-ins, or starts empty if there are none yet.
func OpenBook(filePath string, settings config.CheckIn) (*Book, error) {
	data, err := readFile(filePath)
	if err != nil {
		return nil, err
	}
	return &Book{filePath: filePath, settings: settings, data: data}, nil
}

// StreamIsLive must be called regularly while you are live. It decides when a
// new stream begins, after which everyone can check in again.
func (book *Book) StreamIsLive(startedAt, now time.Time) {
	book.mutex.Lock()
	defer book.mutex.Unlock()
	book.updateStreamWhileLocked(startedAt, now)
	book.saveWhileLocked()
}

func (book *Book) updateStreamWhileLocked(startedAt, now time.Time) {
	stream := &book.data.Stream
	isSameStream := startedAt.Equal(stream.StartedAt) || startedAt.Sub(stream.LastLiveAt) < longestStreamBreak
	if !isSameStream {
		stream.CheckedIn = make(map[string]bool)
	}
	stream.StartedAt = startedAt
	stream.LastLiveAt = now
}

// StartNewStream lets everyone check in again. Only test mode needs it, because
// normally StreamIsLive notices a new stream by itself.
func (book *Book) StartNewStream() {
	book.mutex.Lock()
	defer book.mutex.Unlock()
	book.data.Stream.CheckedIn = make(map[string]bool)
	book.saveWhileLocked()
}

// CheckIn gives the viewer their points and returns the background for their
// banner. The second result is false if they already checked in this stream.
func (book *Book) CheckIn(viewerID, viewerName string, streamStartedAt, now time.Time) (config.Background, bool) {
	book.mutex.Lock()
	defer book.mutex.Unlock()

	book.updateStreamWhileLocked(streamStartedAt, now)
	if book.data.Stream.CheckedIn[viewerID] {
		return config.Background{}, false
	}
	viewer := book.viewerWhileLocked(viewerID, viewerName)
	viewer.Points += book.settings.PointsPerCheckIn
	book.data.Stream.CheckedIn[viewerID] = true
	book.saveViewerWhileLocked(viewerID, viewer)
	return book.equippedBackground(viewer), true
}

// Buy pays for a background and equips it. It returns the reply for the viewer.
func (book *Book) Buy(viewerID, viewerName, backgroundName string) string {
	book.mutex.Lock()
	defer book.mutex.Unlock()

	background, exists := book.settings.FindBackground(backgroundName)
	if !exists {
		return unknownBackgroundReply
	}
	viewer := book.viewerWhileLocked(viewerID, viewerName)
	if book.owns(viewer, background) {
		return fmt.Sprintf("You already own %s. Use it with: !checkin set %s", background.Name, background.Name)
	}
	if viewer.Points < background.Price {
		return fmt.Sprintf("%s costs %d check-in points, and you have %d.", background.Name, background.Price, viewer.Points)
	}
	viewer.Points -= background.Price
	viewer.OwnedBackgrounds = append(viewer.OwnedBackgrounds, background.Name)
	viewer.EquippedBackground = background.Name
	book.saveViewerWhileLocked(viewerID, viewer)
	return fmt.Sprintf("You bought %s, and your next check-in will use it.", background.Name)
}

// Equip switches to a background that the viewer already owns. It returns the
// reply for the viewer.
func (book *Book) Equip(viewerID, viewerName, backgroundName string) string {
	book.mutex.Lock()
	defer book.mutex.Unlock()

	background, exists := book.settings.FindBackground(backgroundName)
	if !exists {
		return unknownBackgroundReply
	}
	viewer := book.viewerWhileLocked(viewerID, viewerName)
	if !book.owns(viewer, background) {
		return fmt.Sprintf("You don't own %s yet. Buy it with: !checkin buy %s", background.Name, background.Name)
	}
	viewer.EquippedBackground = background.Name
	book.saveViewerWhileLocked(viewerID, viewer)
	return fmt.Sprintf("Your next check-in will use %s.", background.Name)
}

// Balance returns the reply that tells a viewer how many points they have.
func (book *Book) Balance(viewerID, viewerName string) string {
	book.mutex.Lock()
	defer book.mutex.Unlock()

	points := book.viewerWhileLocked(viewerID, viewerName).Points
	if points == 1 {
		return "You have 1 check-in point."
	}
	return fmt.Sprintf("You have %d check-in points.", points)
}

// unknownBackgroundReply does not repeat what the viewer typed, so nobody can
// make the bot say something nasty.
const unknownBackgroundReply = "There is no background with that name."

// viewerWhileLocked finds a viewer. A new viewer is only added to the saved
// data by saveViewerWhileLocked, so a refused command leaves nothing behind.
func (book *Book) viewerWhileLocked(viewerID, viewerName string) *savedViewer {
	viewer, exists := book.data.Viewers[viewerID]
	if !exists {
		viewer = &savedViewer{OwnedBackgrounds: []string{}}
	}
	viewer.Name = viewerName
	return viewer
}

func (book *Book) saveViewerWhileLocked(viewerID string, viewer *savedViewer) {
	book.data.Viewers[viewerID] = viewer
	book.saveWhileLocked()
}

func (book *Book) owns(viewer *savedViewer, background config.Background) bool {
	if strings.EqualFold(background.Name, book.settings.StarterBackground) {
		return true
	}
	return slices.ContainsFunc(viewer.OwnedBackgrounds, func(ownedName string) bool {
		return strings.EqualFold(ownedName, background.Name)
	})
}

// equippedBackground falls back to the starter background if the viewer never
// chose one, or if theirs was removed from config.json.
func (book *Book) equippedBackground(viewer *savedViewer) config.Background {
	background, exists := book.settings.FindBackground(viewer.EquippedBackground)
	if !exists || !book.owns(viewer, background) {
		background, _ = book.settings.FindBackground(book.settings.StarterBackground)
	}
	return background
}

// saveWhileLocked only logs a problem. The change stays in memory and is
// included in the next save, so the viewer does not lose anything.
func (book *Book) saveWhileLocked() {
	if err := writeFile(book.filePath, book.data); err != nil {
		log.Printf("COULD NOT SAVE THE CHECK-INS, will try again at the next change: %v", err)
	}
}
