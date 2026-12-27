// Package config loads and checks the bot's settings from config.json.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

type Config struct {
	ClientID         string            `json:"clientId"`
	ClientSecret     string            `json:"clientSecret"`
	BroadcasterLogin string            `json:"broadcasterLogin"`
	BotLogin         string            `json:"botLogin"`
	Port             int               `json:"port"`
	TextCommands     map[string]string `json:"textCommands"`
	TimedMessages    []TimedMessage    `json:"timedMessages"`
	RewardAlerts     []RewardAlert     `json:"rewardAlerts"`
	ChatOverlay      ChatOverlay       `json:"chatOverlay"`
	CheckIn          *CheckIn          `json:"checkIn"` // nil turns the check-in feature off.
}

// ChatOverlay chooses which messages the chat overlay leaves out. By default
// it shows everything that appears in your Twitch chat.
type ChatOverlay struct {
	HideBotMessages bool `json:"hideBotMessages"`
	HideCommands    bool `json:"hideCommands"` // Messages starting with "!".
	// During a shared chat session, hide messages sent in the other channels.
	HideOtherChannels bool `json:"hideOtherChannels"`
}

// TimedMessage is posted every IntervalMinutes, but only if viewers have sent
// at least MinimumChatMessages since the last time it was posted.
type TimedMessage struct {
	Message             string `json:"message"`
	IntervalMinutes     int    `json:"intervalMinutes"`
	MinimumChatMessages int    `json:"minimumChatMessages"`
}

// RewardAlert links a channel point reward to files in the media folder.
type RewardAlert struct {
	RewardTitle     string `json:"rewardTitle"`
	ImageFile       string `json:"imageFile"`
	SoundFile       string `json:"soundFile"`
	DurationSeconds int    `json:"durationSeconds"`
	// WaitForApproval shows the alert only once you mark the redemption as
	// done in the reward queue, so rejected or refunded ones never show.
	// Rewards that skip the queue always show right away.
	WaitForApproval bool `json:"waitForApproval"`
}

// CheckIn holds the settings of the check-in reward, its banner and the
// backgrounds that viewers can buy with check-in points.
type CheckIn struct {
	RewardTitle       string       `json:"rewardTitle"`
	PointsPerCheckIn  int          `json:"pointsPerCheckIn"`
	DurationSeconds   int          `json:"durationSeconds"`
	SoundFile         string       `json:"soundFile"`
	StarterBackground string       `json:"starterBackground"` // Free for every viewer.
	Backgrounds       []Background `json:"backgrounds"`
}

// Background is a banner image from the media folder.
type Background struct {
	Name      string `json:"name"` // What viewers type, for example in "!checkin buy red".
	ImageFile string `json:"imageFile"`
	Price     int    `json:"price"` // In check-in points.
}

func Load(filePath string) (Config, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return Config{}, err
	}
	defer file.Close()

	var loadedConfig Config
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields() // Turns a typo in a setting name into an error.
	if err := decoder.Decode(&loadedConfig); err != nil {
		return Config{}, fmt.Errorf("reading %s: %w", filePath, err)
	}

	loadedConfig.BroadcasterLogin = strings.ToLower(loadedConfig.BroadcasterLogin)
	loadedConfig.BotLogin = strings.ToLower(loadedConfig.BotLogin)

	if err := loadedConfig.validate(); err != nil {
		return Config{}, fmt.Errorf("invalid settings in %s: %w", filePath, err)
	}
	return loadedConfig, nil
}

func (config Config) validate() error {
	if config.ClientID == "" || config.ClientSecret == "" {
		return errors.New("clientId and clientSecret are required")
	}
	if config.BroadcasterLogin == "" || config.BotLogin == "" {
		return errors.New("broadcasterLogin and botLogin are required")
	}
	if config.BroadcasterLogin == config.BotLogin {
		return errors.New("botLogin must be a different account than broadcasterLogin")
	}
	if config.Port < 1 || config.Port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	// Commands ignore upper/lower case, so "!Discord" and "!discord" would clash.
	lowercaseNames := make(map[string]string)
	for commandName := range config.TextCommands {
		if !strings.HasPrefix(commandName, "!") || strings.ContainsAny(commandName, " \t") {
			return fmt.Errorf("text command %q must start with ! and contain no spaces", commandName)
		}
		lowercaseName := strings.ToLower(commandName)
		if otherName, exists := lowercaseNames[lowercaseName]; exists {
			return fmt.Errorf("text commands %q and %q are the same command, because upper/lower case is ignored", otherName, commandName)
		}
		lowercaseNames[lowercaseName] = commandName
	}
	for _, timedMessage := range config.TimedMessages {
		if timedMessage.Message == "" || timedMessage.IntervalMinutes < 1 {
			return errors.New("every timed message needs a message and an intervalMinutes of at least 1")
		}
		if timedMessage.MinimumChatMessages < 0 {
			return errors.New("minimumChatMessages cannot be negative")
		}
	}
	for _, rewardAlert := range config.RewardAlerts {
		if rewardAlert.RewardTitle == "" || rewardAlert.DurationSeconds < 1 {
			return errors.New("every reward alert needs a rewardTitle and a durationSeconds of at least 1")
		}
	}
	if config.CheckIn != nil {
		if err := config.CheckIn.validate(); err != nil {
			return err
		}
		if _, found := config.FindRewardAlert(config.CheckIn.RewardTitle); found {
			return fmt.Errorf("the reward %q is used for both checkIn and rewardAlerts: remove one of them", config.CheckIn.RewardTitle)
		}
	}
	return nil
}

func (checkIn CheckIn) validate() error {
	if checkIn.RewardTitle == "" || checkIn.PointsPerCheckIn < 1 || checkIn.DurationSeconds < 1 {
		return errors.New("checkIn needs a rewardTitle, and a pointsPerCheckIn and durationSeconds of at least 1")
	}
	usedNames := make(map[string]bool)
	for _, background := range checkIn.Backgrounds {
		if background.Name == "" || strings.ContainsAny(background.Name, " \t") {
			return fmt.Errorf("the check-in background name %q must be one word", background.Name)
		}
		if background.ImageFile == "" || background.Price < 0 {
			return fmt.Errorf("the check-in background %q needs an imageFile and a price of 0 or more", background.Name)
		}
		lowercaseName := strings.ToLower(background.Name)
		if usedNames[lowercaseName] {
			return fmt.Errorf("the check-in background %q is listed twice (upper/lower case is ignored)", background.Name)
		}
		usedNames[lowercaseName] = true
	}
	if _, found := checkIn.FindBackground(checkIn.StarterBackground); !found {
		return fmt.Errorf("the starterBackground %q is not in the list of check-in backgrounds", checkIn.StarterBackground)
	}
	return nil
}

// FindBackground returns the background with this name, ignoring upper/lower case.
func (checkIn CheckIn) FindBackground(name string) (Background, bool) {
	for _, background := range checkIn.Backgrounds {
		if strings.EqualFold(background.Name, name) {
			return background, true
		}
	}
	return Background{}, false
}

// FindRewardAlert returns the alert for a reward title, ignoring upper/lower case.
func (config Config) FindRewardAlert(rewardTitle string) (RewardAlert, bool) {
	for _, rewardAlert := range config.RewardAlerts {
		if strings.EqualFold(rewardAlert.RewardTitle, rewardTitle) {
			return rewardAlert, true
		}
	}
	return RewardAlert{}, false
}
