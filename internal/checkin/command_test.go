package checkin

import (
	"context"
	"path/filepath"
	"testing"

	"twitchbot/internal/chatcommands"
)

func TestCheckInCommand(t *testing.T) {
	book := openTestBook(t, filepath.Join(t.TempDir(), "checkins.json"), testSettings)
	book.CheckIn("1", "Sam", streamStart, streamStart)

	for _, testCase := range []struct{ message, expectedPart string }{
		{"!checkin", "Use !checkin buy"},
		{"!checkin sell red", "Use !checkin buy"},
		{"!checkin buy", "Use !checkin buy"},
		{"!checkin balance", "You have 10 check-in points"},
		{"!CheckIn BUY Red", "You bought red"},
		{"!checkin balance", "You have 0 check-in points"},
		{"!checkin set white", "will use white"},
	} {
		registry := chatcommands.NewRegistry() // A new one each time, so there is no cooldown.
		AddCommand(registry, book)
		reply, err := registry.Run(context.Background(), testCase.message, chatcommands.Viewer{ID: "1", Name: "Sam"})
		if err != nil {
			t.Fatal(err)
		}
		expectReply(t, reply, testCase.expectedPart)
	}
}
