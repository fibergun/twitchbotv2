package checkin

import (
	"context"
	"strings"

	"twitchbot/internal/chatcommands"
)

const testUsageReply = "Use !test checkin to check in without the reward, or !test newstream so you can check in again."

// AddTestCommand adds "!test checkin" and "!test newstream". Only use it in test
// mode, because it gives points without a redemption.
func AddTestCommand(registry *chatcommands.Registry, desk *Desk) {
	registry.Add("!test", 0, func(ctx context.Context, viewer chatcommands.Viewer, arguments []string) (string, error) {
		action := ""
		if len(arguments) > 0 {
			action = strings.ToLower(arguments[0])
		}

		switch action {
		case "checkin":
			if !desk.HandleRedemption(ctx, viewer.ID, viewer.Name) {
				return "This check-in does not count, because you already checked in. Use !test newstream first.", nil
			}
			return "You are checked in.", nil
		case "newstream":
			desk.book.StartNewStream()
			return "A new test stream has started, so you can check in again.", nil
		default:
			return testUsageReply, nil
		}
	})
}
