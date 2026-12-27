# Twitch bot

A Twitch bot written in Go. It shows chat and channel point alerts in OBS,
answers commands such as `!followage`, and posts messages on a timer.

## Try the overlays first

This needs Go 1.26 or newer, but no Twitch setup:

```bash
go run . -demo
```

In OBS, add two **Browser Sources**:

- Chat: `http://localhost:8080/overlay/chat`
- Alerts: `http://localhost:8080/overlay/alerts`. Tick **Control audio via OBS** for this one,
  and leave **Shutdown source when not visible** unticked, or alerts that arrive
  while the source is hidden are lost.

The demo uses the `port` from `config.json` if there is one, otherwise 8080.

Stop the demo with Ctrl+C.

## Connect it to Twitch

1. Create a second Twitch account for the bot, and turn on two-factor
   authentication for the account you use on dev.twitch.tv.
2. Register an application at <https://dev.twitch.tv/console/apps>:
   - OAuth Redirect URL: `http://localhost:8080/auth/callback` (must match exactly)
   - Category: Chat Bot
   - Client Type: Confidential
3. Copy `config.example.json` to `config.json` and fill it in.
4. Run `go run .` and open the login links it prints. Log in with your main
   account for `broadcaster` and with the bot account for `bot`. A private
   browser window for the bot login avoids mixing them up.
5. Type `/mod your_bot_account_name` in your chat. This raises the bot's
   message limit.

If you change `port`, change the redirect URL on Twitch and the OBS addresses too.
Always open the bot's pages through `localhost` or `127.0.0.1`: other addresses are refused.

## Settings in config.json

- **textCommands**: commands with a fixed reply. Upper/lower case is ignored, and
  the names of built-in commands (`!ping`, `!commands`, `!followage`) cannot be used.
  A command can be used once every 5 seconds; for `!followage` that limit is
  per viewer.
- **timedMessages**: only posted while you are live, and only if viewers sent
  at least `minimumChatMessages` since the last post.
- **rewardAlerts**: `rewardTitle` must match the reward's name on Twitch. Put
  images and sounds in the `media` folder. `imageFile` or `soundFile` can be
  left empty. With `waitForApproval`, the alert waits until you mark the
  redemption as done in the reward queue, so rejected ones never show.
  Rewards that skip the queue always show right away.
- **chatOverlay**: leave the bot's messages, commands (messages starting with
  `!`) or, during a shared chat, the other channels' messages out of the chat
  overlay. All three are `false` (shown) by default.
- Timed messages are posted at least one minute apart, and chat sent while
  you are offline does not count toward `minimumChatMessages`.

Restart the bot after changing settings.

## Where to find things

| File or folder | What it does |
|---|---|
| `main.go` | Connects all parts. Start reading here. |
| `demo.go` | The `-demo` mode |
| `internal/config` | Loads and checks `config.json` |
| `internal/auth` | Login pages, saving and refreshing tokens |
| `internal/twitchapi` | Requests to Twitch: send a message, look up a follow |
| `internal/eventsub` | Receives chat and reward events, reconnects |
| `internal/chatcommands` | The commands. Add your own in `builtin.go`. |
| `internal/timedmessages` | Messages on a timer |
| `internal/overlay` | The OBS pages. Change their look in `web/*.html`. |

Run the tests with `go test ./...`.

## Good to know

- `config.json` and `tokens.json` contain secrets. Git ignores them, but
  don't open them on stream either.
- Channel points need Affiliate or Partner status. Without it, the bot logs a
  warning and everything else keeps working.
- BTTV, 7TV and FFZ emotes appear as plain text.
