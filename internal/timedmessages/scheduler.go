// Package timedmessages posts recurring messages while the stream is live.
package timedmessages

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"twitchbot/internal/config"
)

// minimumTimeBetweenPosts keeps timed messages with the same interval from
// all appearing at once.
const minimumTimeBetweenPosts = time.Minute

type Scheduler struct {
	timedMessages []config.TimedMessage
	isStreamLive  func(ctx context.Context) (bool, error)
	sendMessage   func(ctx context.Context, message string) error

	viewerMessageCount atomic.Int64

	// postMutex lets only one timed message be posted at a time, and
	// lastPostAt says when the latest one was posted.
	postMutex        sync.Mutex
	lastPostAt       time.Time
	timeBetweenPosts time.Duration // Shortened in tests.
}

func NewScheduler(
	timedMessages []config.TimedMessage,
	isStreamLive func(ctx context.Context) (bool, error),
	sendMessage func(ctx context.Context, message string) error,
) *Scheduler {
	return &Scheduler{
		timedMessages:    timedMessages,
		isStreamLive:     isStreamLive,
		sendMessage:      sendMessage,
		timeBetweenPosts: minimumTimeBetweenPosts,
	}
}

// CountViewerMessage must be called for every message a viewer sends.
func (scheduler *Scheduler) CountViewerMessage() {
	scheduler.viewerMessageCount.Add(1)
}

// Run blocks until ctx is cancelled. Every message has its own timer.
func (scheduler *Scheduler) Run(ctx context.Context) {
	var runningTimers sync.WaitGroup
	for _, timedMessage := range scheduler.timedMessages {
		runningTimers.Go(func() { scheduler.runTimer(ctx, timedMessage) })
	}
	runningTimers.Wait()
}

func (scheduler *Scheduler) runTimer(ctx context.Context, timedMessage config.TimedMessage) {
	ticker := time.NewTicker(time.Duration(timedMessage.IntervalMinutes) * time.Minute)
	defer ticker.Stop()

	countAtLastPost := scheduler.viewerMessageCount.Load()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			countAtLastPost = scheduler.postIfChatIsActive(ctx, timedMessage, countAtLastPost)
		}
	}
}

// postIfChatIsActive returns the message count that the next post is compared
// with: the count at the most recent post, or now if the stream is offline.
func (scheduler *Scheduler) postIfChatIsActive(ctx context.Context, timedMessage config.TimedMessage, countAtLastPost int64) int64 {
	// Check this first, so chat sent while offline never counts once you go live.
	isLive, err := scheduler.isStreamLive(ctx)
	if err != nil {
		log.Printf("Could not check whether the stream is live: %v", err)
		return countAtLastPost
	}
	if !isLive {
		return scheduler.viewerMessageCount.Load()
	}

	scheduler.postMutex.Lock()
	defer scheduler.postMutex.Unlock()
	if err := sleep(ctx, time.Until(scheduler.lastPostAt.Add(scheduler.timeBetweenPosts))); err != nil {
		return countAtLastPost
	}

	// Read the count after waiting, so messages sent meanwhile are included.
	currentCount := scheduler.viewerMessageCount.Load()
	if currentCount-countAtLastPost < int64(timedMessage.MinimumChatMessages) {
		return countAtLastPost
	}
	if err := scheduler.sendMessage(ctx, timedMessage.Message); err != nil {
		log.Printf("Could not send a timed message: %v", err)
		return countAtLastPost
	}
	scheduler.lastPostAt = time.Now()
	return currentCount
}

// sleep waits for duration, which may be zero or negative, unless ctx ends first.
func sleep(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
