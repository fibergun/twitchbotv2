package checkin

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"twitchbot/internal/chatcommands"
	"twitchbot/internal/config"
)

func TestTestCommand(t *testing.T) {
	book := openTestBook(t, filepath.Join(t.TempDir(), "checkins.json"), testSettings)
	banners := 0
	desk := NewDesk(book,
		func(context.Context) (time.Time, bool, error) { return streamStart, true, nil },
		func(string, config.Background) { banners++ })
	registry := chatcommands.NewRegistry()
	AddTestCommand(registry, desk)

	for _, step := range []struct {
		message, expectedPart string
		expectedBanners       int
	}{
		{"!test", "Use !test checkin", 0},
		{"!test checkin", "You are checked in", 1},
		{"!test checkin", "does not count", 1},
		{"!test newstream", "check in again", 1},
		{"!test CheckIn", "You are checked in", 2},
	} {
		reply, err := registry.Run(context.Background(), step.message, chatcommands.Viewer{ID: "1", Name: "Sam"})
		if err != nil {
			t.Fatal(err)
		}
		expectReply(t, reply, step.expectedPart)
		if banners != step.expectedBanners {
			t.Errorf("%s: got %d banners, expected %d", step.message, banners, step.expectedBanners)
		}
	}
	expectReply(t, book.Balance("1", "Sam"), "You have 20")
}
