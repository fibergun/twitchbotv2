package checkin

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"twitchbot/internal/config"
)

func TestEarlyCheckInWaitsUntilTwitchReportsTheStream(t *testing.T) {
	book := openTestBook(t, filepath.Join(t.TempDir(), "checkins.json"), testSettings)
	attempts, banners := 0, 0
	desk := NewDesk(book, func(context.Context) (time.Time, bool, error) {
		attempts++
		switch attempts {
		case 1:
			return time.Time{}, false, nil
		case 2:
			return time.Time{}, false, errors.New("Twitch is down")
		default:
			return streamStart, true, nil
		}
	}, func(viewerName string, background config.Background) {
		banners++
		if viewerName != "Sam" || background.Name != "white" {
			t.Errorf("got a banner for %q with %q", viewerName, background.Name)
		}
	})
	desk.timeBetweenAttempts = time.Millisecond

	desk.HandleRedemption(context.Background(), "1", "Sam")
	desk.HandleRedemption(context.Background(), "1", "Sam") // The second one does not count.
	if banners != 1 {
		t.Errorf("got %d banners, expected 1", banners)
	}
}

func TestOfflineCheckInDoesNotCount(t *testing.T) {
	book := openTestBook(t, filepath.Join(t.TempDir(), "checkins.json"), testSettings)
	attempts := 0
	desk := NewDesk(book, func(context.Context) (time.Time, bool, error) {
		attempts++
		return time.Time{}, false, nil
	}, func(string, config.Background) { t.Error("a banner was shown while offline") })
	desk.timeBetweenAttempts = time.Millisecond

	desk.HandleRedemption(context.Background(), "1", "Sam")
	if attempts != attemptsPerCheckIn || len(book.data.Viewers) != 0 {
		t.Errorf("got %d attempts and %d viewers", attempts, len(book.data.Viewers))
	}
}
