package checkin

import (
	"context"
	"log"
	"time"

	"twitchbot/internal/config"
)

const (
	timeBetweenLiveChecks = time.Minute

	// Twitch can take a few minutes to report that a stream has started, so an
	// early check-in is tried again for a while.
	timeBetweenAttempts = 20 * time.Second
	attemptsPerCheckIn  = 16 // 5 minutes in total.
)

// Desk handles redemptions of the check-in reward.
type Desk struct {
	book            *Book
	streamStartedAt func(ctx context.Context) (startedAt time.Time, isLive bool, err error)
	showBanner      func(viewerName string, background config.Background)

	timeBetweenAttempts time.Duration // Shortened in tests.
}

func NewDesk(
	book *Book,
	streamStartedAt func(ctx context.Context) (startedAt time.Time, isLive bool, err error),
	showBanner func(viewerName string, background config.Background),
) *Desk {
	return &Desk{
		book:                book,
		streamStartedAt:     streamStartedAt,
		showBanner:          showBanner,
		timeBetweenAttempts: timeBetweenAttempts,
	}
}

// WatchStream blocks until ctx is cancelled. It keeps track of when you were
// last live, which tells a short break apart from a new stream.
func (desk *Desk) WatchStream(ctx context.Context) {
	ticker := time.NewTicker(timeBetweenLiveChecks)
	defer ticker.Stop()
	for {
		startedAt, isLive, err := desk.streamStartedAt(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("Could not check whether the stream is live: %v", err)
		} else if isLive {
			desk.book.StreamIsLive(startedAt, time.Now())
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// HandleRedemption checks a viewer in and shows their banner. It returns whether
// the check-in counted. It can take minutes when the stream has only just
// started, so run it in a goroutine.
func (desk *Desk) HandleRedemption(ctx context.Context, viewerID, viewerName string) bool {
	startedAt, isLive := desk.waitUntilLive(ctx)
	if !isLive {
		log.Printf("The check-in of %s does not count, because the stream is not live", viewerName)
		return false
	}
	background, accepted := desk.book.CheckIn(viewerID, viewerName, startedAt, time.Now())
	if !accepted {
		log.Printf("%s already checked in this stream", viewerName)
		return false
	}
	desk.showBanner(viewerName, background)
	return true
}

func (desk *Desk) waitUntilLive(ctx context.Context) (startedAt time.Time, isLive bool) {
	for attempt := 1; ; attempt++ {
		startedAt, isLive, err := desk.streamStartedAt(ctx)
		if err != nil {
			log.Printf("Could not check whether the stream is live for a check-in: %v", err)
		} else if isLive {
			return startedAt, true
		}
		if attempt == attemptsPerCheckIn {
			return time.Time{}, false
		}

		select {
		case <-ctx.Done():
			return time.Time{}, false
		case <-time.After(desk.timeBetweenAttempts):
		}
	}
}
