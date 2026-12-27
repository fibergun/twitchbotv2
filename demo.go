package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"twitchbot/internal/config"
	"twitchbot/internal/eventsub"
	"twitchbot/internal/overlay"
)

// runDemo sends fake events to the overlays, so you can arrange them in OBS
// before setting up anything on Twitch.
func runDemo(ctx context.Context) error {
	overlayServer := overlay.NewServer(mediaFolder)
	router := http.NewServeMux()
	overlayServer.RegisterRoutes(router)
	if err := startWebServer(demoPortFromConfig(), router); err != nil {
		return err
	}
	log.Print("Demo mode: sending a fake message every 2 seconds, and an alert or a check-in every 10 seconds")

	exampleAlert := config.RewardAlert{
		RewardTitle:     "Example Reward",
		ImageFile:       "example.svg",
		SoundFile:       "example.wav",
		DurationSeconds: 5,
	}
	checkInBackgrounds := []config.Background{
		{Name: "white", ImageFile: "checkin-white.png"},
		{Name: "red", ImageFile: "checkin-red.png"},
		{Name: "blue", ImageFile: "checkin-blue.png"},
		{Name: "green", ImageFile: "checkin-green.png"},
	}
	checkInCount := 0

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for messageNumber := 1; ; messageNumber++ {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}

		message := eventsub.ChatMessage{
			MessageID:   fmt.Sprintf("demo-%d", messageNumber),
			ChatterID:   "demo-viewer",
			ChatterName: "DemoViewer",
			Color:       "#1e90ff",
		}
		message.Message.Fragments = []eventsub.MessageFragment{
			{Text: fmt.Sprintf("Hello, this is <b>test message</b> number %d", messageNumber)},
		}
		overlayServer.ShowChatMessage(message)

		switch messageNumber % 10 {
		case 1:
			background := checkInBackgrounds[checkInCount%len(checkInBackgrounds)]
			overlayServer.ShowCheckIn("DemoViewer", background, "example.wav", 5)
			checkInCount++
		case 6:
			overlayServer.ShowRewardAlert(exampleAlert, "DemoViewer")
		}
	}
}

// demoPortFromConfig uses the port from config.json, so the OBS addresses are
// the same in demo mode and for the real bot. Without a config, it uses 8080.
func demoPortFromConfig() int {
	settings, err := config.Load(configFilePath)
	if errors.Is(err, os.ErrNotExist) {
		return defaultPort
	}
	if err != nil {
		log.Printf("Using port %d, because %s has a problem: %v", defaultPort, configFilePath, err)
		return defaultPort
	}
	return settings.Port
}
