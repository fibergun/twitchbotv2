// A Twitch bot with chat commands, timed messages and OBS overlays.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"twitchbot/internal/auth"
	"twitchbot/internal/chatcommands"
	"twitchbot/internal/checkin"
	"twitchbot/internal/config"
	"twitchbot/internal/eventsub"
	"twitchbot/internal/overlay"
	"twitchbot/internal/timedmessages"
	"twitchbot/internal/twitchapi"
)

const (
	configFilePath  = "config.json"
	tokenFilePath   = "tokens.json"
	checkInFilePath = "checkins.json"
	mediaFolder     = "media"
	commandTimeout  = 15 * time.Second
	defaultPort     = 8080
)

func main() {
	demoMode := flag.Bool("demo", false, "show fake chat and alerts in the overlays, without using Twitch")
	testMode := flag.Bool("test", false, "try the bot in your real Twitch chat while you are offline")
	flag.Parse()
	if *demoMode && *testMode {
		log.Fatal("Use -demo or -test, not both")
	}

	// ctx is cancelled when you press Ctrl+C, or when the system asks the bot to
	// stop (SIGTERM, for example from systemd or Docker). That stops every part.
	ctx, stopListening := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopListening()

	var err error
	if *demoMode {
		err = runDemo(ctx)
	} else {
		err = runBot(ctx, *testMode)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

func runBot(ctx context.Context, testMode bool) error {
	settings, err := config.Load(configFilePath)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s not found: copy config.example.json to %s and fill it in", configFilePath, configFilePath)
	}
	if err != nil {
		return err
	}

	baseURL := fmt.Sprintf("http://localhost:%d", settings.Port)
	authManager, err := auth.NewManager(settings.ClientID, settings.ClientSecret, baseURL, tokenFilePath,
		map[auth.AccountRole]string{
			auth.Broadcaster: settings.BroadcasterLogin,
			auth.Bot:         settings.BotLogin,
		})
	if err != nil {
		return err
	}

	overlayServer := overlay.NewServer(mediaFolder)
	router := http.NewServeMux()
	authManager.RegisterRoutes(router)
	overlayServer.RegisterRoutes(router)
	if err := startWebServer(settings.Port, router); err != nil {
		return err
	}

	if err := authManager.WaitUntilLoggedIn(ctx); err != nil {
		return err
	}
	go authManager.CheckTokensEveryHour(ctx)

	broadcasterID := authManager.UserID(auth.Broadcaster)
	botID := authManager.UserID(auth.Bot)
	twitchClient := twitchapi.NewClient(settings.ClientID, authManager)

	isStreamLive := func(ctx context.Context) (bool, error) {
		return twitchClient.IsStreamLive(ctx, broadcasterID)
	}
	streamStartedAt := func(ctx context.Context) (time.Time, bool, error) {
		return twitchClient.StreamStartedAt(ctx, broadcasterID)
	}
	savedCheckIns := checkInFilePath
	if testMode {
		if err := makeSureStreamIsOffline(ctx, isStreamLive); err != nil {
			return err
		}
		var stop context.CancelCauseFunc
		ctx, stop = context.WithCancelCause(ctx)
		defer stop(nil)
		go stopWhenLive(ctx, isStreamLive, timeBetweenLiveChecks, stop)

		testStartedAt := time.Now()
		streamStartedAt = func(context.Context) (time.Time, bool, error) { return testStartedAt, true, nil }
		savedCheckIns = testCheckInFilePath
		log.Printf("TEST MODE: only %s can trigger the bot, and check-ins are saved in %s", settings.BroadcasterLogin, savedCheckIns)
	}

	commandRegistry := chatcommands.NewRegistry()
	checkInDesk, err := setUpCheckIns(settings.CheckIn, savedCheckIns, commandRegistry, streamStartedAt, overlayServer)
	if err != nil {
		return err
	}
	if checkInDesk != nil {
		go checkInDesk.WatchStream(ctx)
		if testMode {
			checkin.AddTestCommand(commandRegistry, checkInDesk)
		}
	}
	if err := chatcommands.AddStandardCommands(commandRegistry, settings.TextCommands, twitchClient, broadcasterID); err != nil {
		return err
	}

	messageScheduler := timedmessages.NewScheduler(settings.TimedMessages, isStreamLive,
		func(ctx context.Context, message string) error {
			return twitchClient.SendChatMessage(ctx, broadcasterID, botID, message, "")
		})
	if !testMode {
		go messageScheduler.Run(ctx)
	}

	// answerCommand runs in its own goroutine, so a slow Twitch request does
	// not hold up other events.
	answerCommand := func(message eventsub.ChatMessage) {
		commandContext, cancelCommand := context.WithTimeout(ctx, commandTimeout)
		defer cancelCommand()

		viewer := chatcommands.Viewer{ID: message.ChatterID, Name: message.ChatterName}
		reply, err := commandRegistry.Run(commandContext, message.Message.Text, viewer)
		if err == nil && reply != "" {
			err = twitchClient.SendChatMessage(commandContext, broadcasterID, botID, reply, message.MessageID)
		}
		if err != nil {
			log.Printf("Command %q failed: %v", message.Message.Text, err)
		}
	}

	// In test mode, viewers in your chat cannot trigger anything.
	isIgnored := func(viewerID string) bool { return testMode && viewerID != broadcasterID }

	eventClient := eventsub.NewClient(broadcasterID, twitchClient, eventsub.Handlers{
		OnChatMessage: func(message eventsub.ChatMessage) {
			// Never react to the bot itself, otherwise it could answer itself forever.
			isFromBot := message.ChatterID == botID
			// In a shared chat, leave viewers of the other channels alone.
			isFromOtherChannel := message.SourceBroadcasterID != "" && message.SourceBroadcasterID != broadcasterID
			isCommand := strings.HasPrefix(message.Message.Text, "!")

			overlaySettings := settings.ChatOverlay
			hideInOverlay := (isFromBot && overlaySettings.HideBotMessages) ||
				(isFromOtherChannel && overlaySettings.HideOtherChannels) ||
				(isCommand && overlaySettings.HideCommands)
			if !hideInOverlay {
				overlayServer.ShowChatMessage(message)
			}

			if isFromBot || isFromOtherChannel || isIgnored(message.ChatterID) {
				return
			}
			messageScheduler.CountViewerMessage()
			if isCommand {
				go answerCommand(message)
			}
		},
		OnRewardRedemption: func(redemption eventsub.RewardRedemption) {
			if isIgnored(redemption.ViewerID) {
				return
			}
			if checkInDesk != nil && strings.EqualFold(redemption.Reward.Title, settings.CheckIn.RewardTitle) {
				go checkInDesk.HandleRedemption(ctx, redemption.ViewerID, redemption.ViewerName)
				return
			}
			rewardAlert, found := settings.FindRewardAlert(redemption.Reward.Title)
			if !found {
				log.Printf("No alert in config.json for the reward %q", redemption.Reward.Title)
				return
			}
			// Rewards that skip the queue arrive already fulfilled.
			if rewardAlert.WaitForApproval && redemption.Status != "fulfilled" {
				return // Shown later by OnRewardStatusChanged, if you approve it.
			}
			overlayServer.ShowRewardAlert(rewardAlert, redemption.ViewerName)
		},
		OnRewardStatusChanged: func(redemption eventsub.RewardRedemption) {
			rewardAlert, found := settings.FindRewardAlert(redemption.Reward.Title)
			if found && rewardAlert.WaitForApproval && redemption.Status == "fulfilled" && !isIgnored(redemption.ViewerID) {
				overlayServer.ShowRewardAlert(rewardAlert, redemption.ViewerName)
			}
		},
		OnMessageDeleted: func(deleted eventsub.MessageDeleted) {
			overlayServer.RemoveMessage(deleted.MessageID)
		},
		OnViewerMessagesCleared: func(cleared eventsub.ViewerMessagesCleared) {
			overlayServer.RemoveViewerMessages(cleared.ViewerID)
		},
		OnChatCleared: overlayServer.ClearChat,
	})
	eventClient.Run(ctx) // Blocks until Ctrl+C, or until you go live in test mode.
	if errors.Is(context.Cause(ctx), errStreamIsLive) {
		return errStreamIsLive
	}
	return nil
}

// setUpCheckIns loads the saved check-ins and adds the !checkin command. It
// returns nil if config.json has no checkIn section.
func setUpCheckIns(
	settings *config.CheckIn,
	filePath string,
	commandRegistry *chatcommands.Registry,
	streamStartedAt func(ctx context.Context) (startedAt time.Time, isLive bool, err error),
	overlayServer *overlay.Server,
) (*checkin.Desk, error) {
	if settings == nil {
		log.Print("Check-ins are off: config.json has no checkIn section")
		return nil, nil
	}
	book, err := checkin.OpenBook(filePath, *settings)
	if err != nil {
		return nil, err
	}
	checkin.AddCommand(commandRegistry, book)

	return checkin.NewDesk(book, streamStartedAt,
		func(viewerName string, background config.Background) {
			overlayServer.ShowCheckIn(viewerName, background, settings.SoundFile, settings.DurationSeconds)
		}), nil
}

// startWebServer only listens on this computer (127.0.0.1), so nobody else on
// the network can open the overlays or login pages.
func startWebServer(port int, router http.Handler) error {
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("starting the web server (is the bot already running?): %w", err)
	}
	webServer := &http.Server{Handler: onlyLocalAddresses(port, router), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := webServer.Serve(listener); err != nil {
			log.Fatalf("The web server stopped: %v", err)
		}
	}()

	log.Printf("Chat overlay:   http://localhost:%d/overlay/chat", port)
	log.Printf("Alerts overlay: http://localhost:%d/overlay/alerts", port)
	return nil
}

// onlyLocalAddresses refuses requests addressed to any other host name. A
// website could otherwise point its own domain name at 127.0.0.1 ("DNS
// rebinding") and use it to reach the bot from your browser.
func onlyLocalAddresses(port int, next http.Handler) http.Handler {
	allowedHosts := map[string]bool{
		fmt.Sprintf("localhost:%d", port): true,
		fmt.Sprintf("127.0.0.1:%d", port): true,
	}
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !allowedHosts[strings.ToLower(request.Host)] {
			http.Error(writer, "Open this page through localhost instead.", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(writer, request)
	})
}
