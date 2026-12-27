package chatcommands

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDescribeTimeBetween(t *testing.T) {
	testCases := []struct{ start, end, expected string }{
		{"2024-01-10", "2025-03-15", "1 year, 2 months, 5 days"},
		{"2025-05-01", "2025-05-01", "less than a day"},
		{"2025-05-01", "2025-05-02", "1 day"},
		{"2025-01-31", "2025-02-28", "1 month"},
		{"2025-01-31", "2025-03-01", "1 month, 1 day"},
		{"2024-02-29", "2025-02-28", "1 year"},
		{"2024-12-20", "2025-01-19", "30 days"},
	}
	for _, testCase := range testCases {
		start, _ := time.Parse(time.DateOnly, testCase.start)
		end, _ := time.Parse(time.DateOnly, testCase.end)
		if result := describeTimeBetween(start, end); result != testCase.expected {
			t.Errorf("%s to %s: got %q, expected %q", testCase.start, testCase.end, result, testCase.expected)
		}
	}
}

type fakeFollowChecker struct{ followedAt time.Time }

func (checker fakeFollowChecker) FollowedAt(context.Context, string, string) (time.Time, bool, error) {
	return checker.followedAt, !checker.followedAt.IsZero(), nil
}

func TestCommandsAndCooldown(t *testing.T) {
	registry := NewRegistry()
	if err := AddStandardCommands(registry, map[string]string{"!Discord": "invite"}, fakeFollowChecker{}, "broadcaster-id"); err != nil {
		t.Fatal(err)
	}
	viewer := Viewer{ID: "viewer-id", Name: "Sam"}

	testCases := []struct{ message, expectedReply string }{
		{"!DISCORD please", "invite"},
		{"!discord", ""}, // Still cooling down.
		{"!unknown", ""},
		{"   ", ""},
		{"!followage", "Sam is not following the channel yet."},
		{"!commands", "Commands: !commands, !discord, !followage, !ping"},
	}
	for _, testCase := range testCases {
		reply, err := registry.Run(context.Background(), testCase.message, viewer)
		if err != nil || reply != testCase.expectedReply {
			t.Errorf("%q: got %q (error: %v), expected %q", testCase.message, reply, err, testCase.expectedReply)
		}
	}
}

func TestBuiltInNamesCannotBeReused(t *testing.T) {
	err := AddStandardCommands(NewRegistry(), map[string]string{"!PING": "my own pong"}, fakeFollowChecker{}, "broadcaster-id")
	if err == nil {
		t.Fatal("a text command named like a built-in command should be refused")
	}
}

func TestArgumentsAreTheWordsAfterTheCommand(t *testing.T) {
	registry := NewRegistry()
	registry.Add("!echo", 0, func(_ context.Context, _ Viewer, arguments []string) (string, error) {
		return strings.Join(arguments, "|"), nil
	})
	if reply, _ := registry.Run(context.Background(), "!Echo  buy   Red ", Viewer{}); reply != "buy|Red" {
		t.Errorf("got %q", reply)
	}
}

func TestPerViewerCooldown(t *testing.T) {
	registry := NewRegistry()
	registry.AddPerViewer("!mine", time.Minute, func(_ context.Context, viewer Viewer, _ []string) (string, error) {
		return "hi " + viewer.Name, nil
	})
	run := func(viewer Viewer, expectedReply string) {
		t.Helper()
		if reply, _ := registry.Run(context.Background(), "!mine", viewer); reply != expectedReply {
			t.Errorf("got %q, expected %q", reply, expectedReply)
		}
	}
	sam, alex := Viewer{ID: "1", Name: "Sam"}, Viewer{ID: "2", Name: "Alex"}
	run(sam, "hi Sam")
	run(alex, "hi Alex") // Sam's cooldown does not block Alex.
	run(sam, "")         // But Sam must wait.
}

func TestFailedCommandDoesNotStartCooldown(t *testing.T) {
	registry := NewRegistry()
	shouldFail := true
	registry.Add("!flaky", time.Minute, func(context.Context, Viewer, []string) (string, error) {
		if shouldFail {
			return "", errors.New("Twitch is down")
		}
		return "ok", nil
	})
	if _, err := registry.Run(context.Background(), "!flaky", Viewer{}); err == nil {
		t.Fatal("expected an error")
	}
	shouldFail = false
	if reply, err := registry.Run(context.Background(), "!flaky", Viewer{}); reply != "ok" || err != nil {
		t.Fatalf("got %q (error: %v), expected the command to work right after a failure", reply, err)
	}
}
