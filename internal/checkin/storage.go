// Package checkin gives viewers points for checking in, and lets them spend
// those points on backgrounds for their check-in banner.
package checkin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// savedData is everything that must survive a restart of the bot.
type savedData struct {
	Stream  savedStream             `json:"stream"`
	Viewers map[string]*savedViewer `json:"viewers"` // By Twitch user ID, because names can change.
}

type savedStream struct {
	StartedAt  time.Time `json:"startedAt"`
	LastLiveAt time.Time `json:"lastLiveAt"` // The last time the bot saw that you were live.
	// CheckedIn holds the user IDs of everyone who checked in this stream.
	CheckedIn map[string]bool `json:"checkedIn"`
}

type savedViewer struct {
	Name               string   `json:"name"` // Only there to make the file readable for you.
	Points             int      `json:"points"`
	OwnedBackgrounds   []string `json:"ownedBackgrounds"`   // Without the free starter background.
	EquippedBackground string   `json:"equippedBackground"` // Empty for the starter background.
}

// readFile returns empty data if the file does not exist yet.
func readFile(filePath string) (savedData, error) {
	var data savedData
	fileContents, err := os.ReadFile(filePath)
	if err == nil {
		err = json.Unmarshal(fileContents, &data)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return savedData{}, fmt.Errorf("reading the saved check-ins in %s: %w", filePath, err)
	}

	if data.Viewers == nil {
		data.Viewers = make(map[string]*savedViewer)
	}
	if data.Stream.CheckedIn == nil {
		data.Stream.CheckedIn = make(map[string]bool)
	}
	return data, nil
}

// writeFile writes to a temporary file first, so a crash halfway through
// cannot damage the existing file.
func writeFile(filePath string, data savedData) error {
	fileContents, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	temporaryPath := filePath + ".tmp"
	temporaryFile, err := os.OpenFile(temporaryPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = temporaryFile.Write(fileContents)
	if err == nil {
		err = temporaryFile.Sync() // Make sure it is on the disk before it replaces the old file.
	}
	if closeErr := temporaryFile.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temporaryPath, filePath)
}
