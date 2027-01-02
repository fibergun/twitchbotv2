# Twitch bot

A Twitch bot written in Go. It shows chat and channel point alerts in OBS,
answers commands such as `!followage`, posts messages on a timer, and lets
viewers check in once per stream.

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

## Check-ins

Viewers redeem a channel point reward to check in, once per stream. A banner
slides in at the top right of the alerts overlay, and they get check-in points
to spend on other banner backgrounds.

To turn it on:

1. On Twitch, create a reward called `Check-in` that costs 1 channel point. Limit it
   to one redemption per user per stream, and let it skip the reward queue.
2. Copy the `checkIn` section from `config.example.json` to your `config.json`,
   and restart the bot. Without that section, check-ins are off.
3. In OBS, let the alerts Browser Source reach the right edge of the canvas.
   The banner is 600x150 pixels.

| Command | What it does |
|---|---|
| `!checkin buy <name>` | Buys a background and uses it from the next check-in on |
| `!checkin set <name>` | Switches to a background the viewer already owns |
| `!checkin balance` | Shows the viewer's check-in points |

Points and backgrounds are saved in `checkins.json`.

- **Make a backup of `checkins.json`** now and then. It only exists on your computer.
- Close the bot before you edit that file, or your changes are overwritten.
- Check-ins only count while you are live. If the stream is back within 30
  minutes, it still counts as the same stream.
- Check-ins made while the bot is closed are lost. If the bot is closed while
  your stream drops, viewers may be able to check in twice.
- If you reject a check-in in the reward queue, the viewer keeps the points.

## Test it while you are offline

```bash
go run . -test
```

Test mode uses your real Twitch chat, `config.json` and OBS overlays, but acts as
if you are live. Finish "Connect it to Twitch" first, and close the normal bot.
Then type commands in your own chat **with your streamer account**. The bot
ignores its own account, and in test mode every viewer too.

| Test command | What it does |
|---|---|
| `!test checkin` | Checks you in without the channel point reward |
| `!test newstream` | Starts a new pretend stream, so you can check in again |

- Points and purchases go to `checkins-test.json`, never to `checkins.json`. Close
  the bot and delete that file to start from zero.
- Timed messages are off.
- It does not start while you are live, and stops when you go live. Twitch can take
  a few minutes to report that, and viewers' check-ins are lost until you start
  the normal bot.
- Your chat is public, so anyone there sees your commands and the bot's replies.
- To test the real reward, turn off its limit per user per stream on Twitch, redeem
  it with your streamer account, and turn the limit back on. Twitch does not seem to
  offer rewards with that limit while you are offline.

## Settings in config.json

- **textCommands**: commands with a fixed reply. Upper/lower case is ignored, and
  the names of built-in commands (`!ping`, `!commands`, `!followage`, and `!checkin`
  when check-ins are on) cannot be used.
  A command can be used once every 5 seconds; for `!followage` and
  `!checkin` that limit is per viewer.
- **timedMessages**: only posted while you are live, and only if viewers sent
  at least `minimumChatMessages` since the last post.
- **rewardAlerts**: `rewardTitle` must match the reward's name on Twitch. Put
  images and sounds in the `media` folder. `imageFile` or `soundFile` can be
  left empty. With `waitForApproval`, the alert waits until you mark the
  redemption as done in the reward queue, so rejected ones never show.
  Rewards that skip the queue always show right away.
- **checkIn**: `pointsPerCheckIn` is what one check-in gives, and `durationSeconds`
  is how long the banner stays. A sound stops when the banner leaves. Each
  background needs a `name` of one word, an `imageFile` from the `media` folder and
  a `price` in check-in points. Images are 600x150 pixels and can be translucent.
  Every viewer owns the `starterBackground` for free.
  The reward cannot also be in `rewardAlerts`.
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
| `testmode.go` | Checks that you are offline for the `-test` mode |
| `internal/config` | Loads and checks `config.json` |
| `internal/auth` | Login pages, saving and refreshing tokens |
| `internal/twitchapi` | Requests to Twitch: send a message, look up a follow |
| `internal/eventsub` | Receives chat and reward events, reconnects |
| `internal/chatcommands` | The commands. Add your own in `builtin.go`. |
| `internal/checkin` | Check-ins, points and backgrounds. The rules are in `book.go`. |
| `internal/timedmessages` | Messages on a timer |
| `internal/overlay` | The OBS pages. Change their look in `web/*.html`. |

Run the tests with `go test ./...`.

## Good to know

- `config.json` and `tokens.json` contain secrets. Git ignores them, but
  don't open them on stream either. `checkins.json` and `checkins-test.json` are
  ignored too, because `checkins.json` lists your viewers.
- Channel points need Affiliate or Partner status. Without it, the bot logs a
  warning and everything else keeps working.
- The alerts overlay constantly plays a tone that is too low and soft to hear.
  Without it, OBS cuts off the start of every sound on stream and in recordings.
- BTTV, 7TV and FFZ emotes appear as plain text.
