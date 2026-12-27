package checkin

import (
	"context"
	"strings"
	"time"

	"twitchbot/internal/chatcommands"
)

const (
	commandName     = "!checkin"
	commandCooldown = 2 * time.Second // Short, so viewers can buy and set right after each other.
	usageReply      = "Use !checkin buy <name> to buy a background, !checkin set <name> to use one you own, or !checkin balance to see your points."
)

// AddCommand adds "!checkin buy <name>", "!checkin set <name>" and "!checkin balance".
func AddCommand(registry *chatcommands.Registry, book *Book) {
	registry.AddPerViewer(commandName, commandCooldown,
		func(_ context.Context, viewer chatcommands.Viewer, arguments []string) (string, error) {
			action, backgroundName := "", ""
			if len(arguments) > 0 {
				action = strings.ToLower(arguments[0])
			}
			if len(arguments) > 1 {
				backgroundName = arguments[1]
			}

			switch {
			case action == "balance":
				return book.Balance(viewer.ID, viewer.Name), nil
			case action == "buy" && backgroundName != "":
				return book.Buy(viewer.ID, viewer.Name, backgroundName), nil
			case action == "set" && backgroundName != "":
				return book.Equip(viewer.ID, viewer.Name, backgroundName), nil
			default:
				return usageReply, nil
			}
		})
}
