package timedmessages

import (
	"context"
	"sync"
	"testing"
	"time"

	"twitchbot/internal/config"
)

func TestOnlyPostsWhenLiveAndChatIsActive(t *testing.T) {
	isLive := false
	sentMessages := 0
	scheduler := NewScheduler(nil,
		func(context.Context) (bool, error) { return isLive, nil },
		func(context.Context, string) error { sentMessages++; return nil })
	scheduler.timeBetweenPosts = 0
	timedMessage := config.TimedMessage{Message: "hi", MinimumChatMessages: 2}

	expectSent := func(situation string, countAtLastPost int64, expectedTotal int) int64 {
		t.Helper()
		newCount := scheduler.postIfChatIsActive(context.Background(), timedMessage, countAtLastPost)
		if sentMessages != expectedTotal {
			t.Fatalf("%s: %d messages sent, expected %d", situation, sentMessages, expectedTotal)
		}
		return newCount
	}

	count := expectSent("quiet chat", 0, 0)
	scheduler.CountViewerMessage()
	scheduler.CountViewerMessage()
	count = expectSent("offline", count, 0)
	isLive = true
	count = expectSent("just went live: chat from while offline does not count", count, 0)
	scheduler.CountViewerMessage()
	scheduler.CountViewerMessage()
	count = expectSent("live and active", count, 1)
	expectSent("quiet again", count, 1)
}

func TestPostsAreSpacedOut(t *testing.T) {
	var mutex sync.Mutex
	var sentAt []time.Time
	scheduler := NewScheduler(nil,
		func(context.Context) (bool, error) { return true, nil },
		func(context.Context, string) error {
			mutex.Lock()
			defer mutex.Unlock()
			sentAt = append(sentAt, time.Now())
			return nil
		})
	scheduler.timeBetweenPosts = 200 * time.Millisecond

	var posting sync.WaitGroup
	for range 2 {
		posting.Go(func() {
			scheduler.postIfChatIsActive(context.Background(), config.TimedMessage{Message: "hi"}, 0)
		})
	}
	posting.Wait()

	if len(sentAt) != 2 {
		t.Fatalf("%d messages sent, expected 2", len(sentAt))
	}
	gap := sentAt[1].Sub(sentAt[0]).Abs()
	if gap < scheduler.timeBetweenPosts {
		t.Errorf("messages were posted %s apart, expected at least %s", gap, scheduler.timeBetweenPosts)
	}
}
