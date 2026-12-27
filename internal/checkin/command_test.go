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

func TestCheckInCommandIsLimitedPerViewer(t *testing.T) {
	book := openTestBook(t, filepath.Join(t.TempDir(), "checkins.json"), testSettings)
	registry := chatcommands.NewRegistry()
	AddCommand(registry, book)
	run := func(viewerID, message string) string {
		reply, err := registry.Run(context.Background(), message, chatcommands.Viewer{ID: viewerID})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}

	expectReply(t, run("1", "!checkin balance"), "You have 0")
	if reply := run("1", "!checkin set white"); reply != "" {
		t.Errorf("the same viewer got %q, expected no reply yet", reply)
	}
	expectReply(t, run("2", "!checkin balance"), "You have 0")
}
