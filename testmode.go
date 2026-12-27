package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"
)

// Test mode (-test) uses your real Twitch chat, but acts as if you are live and
// saves check-ins in their own file. Only your own account can trigger the bot.

const (
	testCheckInFilePath   = "checkins-test.json"
	timeBetweenLiveChecks = time.Minute
)

var errStreamIsLive = errors.New("you are live, so test mode is off: start the normal bot with \"go run .\"")

type liveCheck func(ctx context.Context) (isLive bool, err error)

// makeSureStreamIsOffline also refuses when Twitch does not answer, because
// test mode during a real stream would ignore your viewers.
func makeSureStreamIsOffline(ctx context.Context, isStreamLive liveCheck) error {
	isLive, err := isStreamLive(ctx)
	if err != nil {
		return fmt.Errorf("test mode could not check that you are offline: %w", err)
	}
	if isLive {
		return errStreamIsLive
	}
	return nil
}

// stopWhenLive blocks until ctx is cancelled, or until you go live. In that case
// it calls stop.
func stopWhenLive(ctx context.Context, isStreamLive liveCheck, timeBetweenChecks time.Duration, stop context.CancelCauseFunc) {
	ticker := time.NewTicker(timeBetweenChecks)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		isLive, err := isStreamLive(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("Could not check whether you went live: %v", err)
		} else if isLive {
			stop(errStreamIsLive)
			return
		}
	}
}
