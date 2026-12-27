package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExampleConfigIsValid(t *testing.T) {
	settings, err := Load("../../config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, found := settings.FindRewardAlert("example REWARD"); !found {
		t.Error("reward titles should ignore upper/lower case")
	}
}

func TestCheckInSettings(t *testing.T) {
	const white = `{"name": "white", "imageFile": "white.png", "price": 0}`
	testCases := []struct {
		situation, starter, backgrounds, rewardAlerts string
		isValid                                       bool
	}{
		{"valid", "White", white, "", true},
		{"unknown starter", "red", white, "", false},
		{"name used twice", "white", white + `, {"name": "WHITE", "imageFile": "a.png"}`, "", false},
		{"name of two words", "white", white + `, {"name": "dark red", "imageFile": "a.png"}`, "", false},
		{"negative price", "white", white + `, {"name": "red", "imageFile": "a.png", "price": -1}`, "", false},
		{"reward also used for an alert", "white", white, `{"rewardTitle": "check-in", "durationSeconds": 1}`, false},
	}
	for _, testCase := range testCases {
		contents := `{"clientId": "a", "clientSecret": "b", "broadcasterLogin": "c", "botLogin": "d", "port": 8080,
			"rewardAlerts": [` + testCase.rewardAlerts + `],
			"checkIn": {"rewardTitle": "Check-in", "pointsPerCheckIn": 10, "durationSeconds": 5,
				"starterBackground": "` + testCase.starter + `", "backgrounds": [` + testCase.backgrounds + `]}}`
		filePath := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(filePath, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(filePath); (err == nil) != testCase.isValid {
			t.Errorf("%s: got error %v", testCase.situation, err)
		}
	}
}

func TestMisspelledSettingIsRefused(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(filePath, []byte(`{"clientID2": "x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(filePath); err == nil || !strings.Contains(err.Error(), "clientID2") {
		t.Fatalf("got error %v", err)
	}
}

func TestInvalidSettingsAreRefused(t *testing.T) {
	const validStart = `"clientId": "a", "clientSecret": "b", "broadcasterLogin": "c", "botLogin": "d", "port": 8080`
	testCases := map[string]string{
		"same command in two cases": `{` + validStart + `, "textCommands": {"!Discord": "a", "!discord": "b"}}`,
		"negative minimum":          `{` + validStart + `, "timedMessages": [{"message": "a", "intervalMinutes": 1, "minimumChatMessages": -1}]}`,
	}
	for situation, contents := range testCases {
		filePath := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(filePath, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(filePath); err == nil {
			t.Errorf("%s: expected an error", situation)
		}
	}
}
