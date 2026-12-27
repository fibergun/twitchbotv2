package checkin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twitchbot/internal/config"
)

var (
	testSettings = config.CheckIn{
		RewardTitle: "Check-in", PointsPerCheckIn: 10, DurationSeconds: 5, StarterBackground: "white",
		Backgrounds: []config.Background{
			{Name: "white", ImageFile: "white.png"},
			{Name: "red", ImageFile: "red.png", Price: 10},
			{Name: "gold", ImageFile: "gold.png", Price: 50},
		},
	}
	streamStart = time.Date(2026, 12, 27, 19, 0, 0, 0, time.UTC)
)

func openTestBook(t *testing.T, filePath string, settings config.CheckIn) *Book {
	t.Helper()
	book, err := OpenBook(filePath, settings)
	if err != nil {
		t.Fatal(err)
	}
	return book
}

func expectCheckIn(t *testing.T, book *Book, startedAt, now time.Time, expectedAccepted bool, expectedBackground string) {
	t.Helper()
	background, accepted := book.CheckIn("1", "Sam", startedAt, now)
	if accepted != expectedAccepted || background.Name != expectedBackground {
		t.Errorf("got %q, %v, expected %q, %v", background.Name, accepted, expectedBackground, expectedAccepted)
	}
}

func expectReply(t *testing.T, reply, expectedPart string) {
	t.Helper()
	if !strings.Contains(reply, expectedPart) {
		t.Errorf("got reply %q, expected it to contain %q", reply, expectedPart)
	}
}

func TestOneCheckInPerStream(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "checkins.json")
	book := openTestBook(t, filePath, testSettings)
	expectCheckIn(t, book, streamStart, streamStart.Add(time.Minute), true, "white")
	expectCheckIn(t, book, streamStart, streamStart.Add(2*time.Minute), false, "")

	// Restarting the bot hours later, during the same stream, changes nothing.
	book = openTestBook(t, filePath, testSettings)
	expectCheckIn(t, book, streamStart, streamStart.Add(3*time.Hour), false, "")

	// The stream drops and is back after 29 minutes: still the same stream.
	secondStart := streamStart.Add(3*time.Hour + 29*time.Minute)
	expectCheckIn(t, book, secondStart, secondStart.Add(time.Minute), false, "")

	// It ends an hour later and starts again 30 minutes after that.
	lastLive := secondStart.Add(time.Hour)
	book.StreamIsLive(secondStart, lastLive)
	thirdStart := lastLive.Add(30 * time.Minute)
	expectCheckIn(t, book, thirdStart, thirdStart.Add(time.Minute), true, "white")

	if points := book.data.Viewers["1"].Points; points != 20 {
		t.Errorf("got %d points, expected 20", points)
	}
}

func TestBuyAndEquip(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "checkins.json")
	book := openTestBook(t, filePath, testSettings)
	expectReply(t, book.Buy("1", "Sam", "red"), "costs 10 check-in points, and you have 0")
	expectReply(t, book.Equip("1", "Sam", "red"), "don't own red")
	expectReply(t, book.Buy("1", "Sam", "white"), "already own")

	if len(book.data.Viewers) != 0 {
		t.Error("refused commands should not add a viewer")
	}

	book.CheckIn("1", "Sam", streamStart, streamStart)
	expectReply(t, book.Buy("1", "Sam", "purple"), "no background with that name")
	expectReply(t, book.Buy("1", "Sam", "RED"), "You bought red")
	expectReply(t, book.Buy("1", "Sam", "red"), "already own")
	if points := book.data.Viewers["1"].Points; points != 0 {
		t.Errorf("got %d points left, expected 0", points)
	}

	// Another viewer does not own it.
	expectReply(t, book.Equip("2", "Alex", "red"), "don't own red")

	// The purchase survives a restart and a new name.
	book = openTestBook(t, filePath, testSettings)
	nextStream := streamStart.Add(24 * time.Hour)
	expectCheckIn(t, book, nextStream, nextStream, true, "red")
	expectReply(t, book.Equip("1", "SamTheSecond", "White"), "will use white")
	nextStream = nextStream.Add(24 * time.Hour)
	expectCheckIn(t, book, nextStream, nextStream, true, "white")
}

func TestRemovedBackgroundFallsBackToStarter(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "checkins.json")
	book := openTestBook(t, filePath, testSettings)
	book.CheckIn("1", "Sam", streamStart, streamStart)
	book.Buy("1", "Sam", "red")

	withoutRed := testSettings
	withoutRed.Backgrounds = testSettings.Backgrounds[:1]
	nextStream := streamStart.Add(24 * time.Hour)
	expectCheckIn(t, openTestBook(t, filePath, withoutRed), nextStream, nextStream, true, "white")

	// It comes back once it is in config.json again.
	nextStream = nextStream.Add(24 * time.Hour)
	expectCheckIn(t, openTestBook(t, filePath, testSettings), nextStream, nextStream, true, "red")
}

func TestDamagedFileIsNotOverwritten(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "checkins.json")
	if err := os.WriteFile(filePath, []byte(`{"viewers": {`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBook(filePath, testSettings); err == nil {
		t.Fatal("expected an error for a damaged file")
	}
}
