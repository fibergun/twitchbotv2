package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTestModeOnlyStartsWhileOffline(t *testing.T) {
	check := func(isLive bool, err error) error {
		return makeSureStreamIsOffline(context.Background(), func(context.Context) (bool, error) { return isLive, err })
	}
	if err := check(false, nil); err != nil {
		t.Errorf("refused to start while offline: %v", err)
	}
	if err := check(true, nil); !errors.Is(err, errStreamIsLive) {
		t.Errorf("got %v while live", err)
	}
	if err := check(false, errors.New("Twitch is down")); err == nil {
		t.Error("started without knowing whether the stream is live")
	}
}

func TestTestModeStopsWhenYouGoLive(t *testing.T) {
	ctx, stop := context.WithCancelCause(context.Background())
	defer stop(nil)

	checks := 0
	stopWhenLive(ctx, func(context.Context) (bool, error) {
		checks++
		switch checks {
		case 1:
			return false, nil
		case 2:
			return false, errors.New("Twitch is down")
		default:
			return true, nil
		}
	}, time.Millisecond, stop)

	if checks != 3 || !errors.Is(context.Cause(ctx), errStreamIsLive) {
		t.Errorf("stopped after %d checks because of %v", checks, context.Cause(ctx))
	}
}
