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
