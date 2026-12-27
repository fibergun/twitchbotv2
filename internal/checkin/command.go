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
	usageReply      = "Use !checkin buy <name> to buy a background, or !checkin set <name> to use one you own."
)

// AddCommand adds "!checkin buy <name>" and "!checkin set <name>".
func AddCommand(registry *chatcommands.Registry, book *Book) {
	registry.AddPerViewer(commandName, commandCooldown,
		func(_ context.Context, viewer chatcommands.Viewer, arguments []string) (string, error) {
			if len(arguments) != 2 {
				return usageReply, nil
			}
			backgroundName := arguments[1]
			switch strings.ToLower(arguments[0]) {
			case "buy":
				return book.Buy(viewer.ID, viewer.Name, backgroundName), nil
			case "set":
				return book.Equip(viewer.ID, viewer.Name, backgroundName), nil
			default:
				return usageReply, nil
			}
		})
}
