package chatcommands

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const defaultCooldown = 5 * time.Second

// FollowChecker looks up follows. *twitchapi.Client implements it.
type FollowChecker interface {
	FollowedAt(ctx context.Context, broadcasterID, viewerID string) (followedAt time.Time, isFollowing bool, err error)
}

// AddStandardCommands adds the built-in commands and the ones from config.json.
// It returns an error if config.json uses the name of a built-in command.
func AddStandardCommands(registry *Registry, textCommands map[string]string, followChecker FollowChecker, broadcasterID string) error {
	registry.AddText("!ping", defaultCooldown, "Pong!")
	registry.Add("!commands", defaultCooldown, func(context.Context, Viewer, []string) (string, error) {
		return "Commands: " + strings.Join(registry.Names(), ", "), nil
	})
	registry.AddPerViewer("!followage", defaultCooldown, followageHandler(followChecker, broadcasterID))

	for commandName, reply := range textCommands {
		if registry.Has(commandName) {
			return fmt.Errorf("the text command %q in config.json has the name of a built-in command: pick another name", commandName)
		}
		registry.AddText(commandName, defaultCooldown, reply)
	}
	return nil
}

func followageHandler(followChecker FollowChecker, broadcasterID string) CommandHandler {
	return func(ctx context.Context, viewer Viewer, _ []string) (string, error) {
		if viewer.ID == broadcasterID {
			return "You can't follow your own channel!", nil
		}
		followedAt, isFollowing, err := followChecker.FollowedAt(ctx, broadcasterID, viewer.ID)
		if err != nil {
			return "", err
		}
		if !isFollowing {
			return fmt.Sprintf("%s is not following the channel yet.", viewer.Name), nil
		}
		return fmt.Sprintf("%s has been following for %s.", viewer.Name, describeTimeBetween(followedAt, time.Now())), nil
	}
}

// describeTimeBetween gives a readable duration such as "1 year, 2 months, 5 days".
func describeTimeBetween(start, end time.Time) string {
	start, end = start.UTC(), end.UTC()

	totalMonths := (end.Year()-start.Year())*12 + int(end.Month()) - int(start.Month())
	if addMonths(start, totalMonths).After(end) {
		totalMonths-- // The last month is not complete yet.
	}
	days := int(end.Sub(addMonths(start, totalMonths)).Hours() / 24)

	var parts []string
	for _, part := range []struct {
		amount int
		unit   string
	}{{totalMonths / 12, "year"}, {totalMonths % 12, "month"}, {days, "day"}} {
		if part.amount == 1 {
			parts = append(parts, "1 "+part.unit)
		} else if part.amount > 1 {
			parts = append(parts, fmt.Sprintf("%d %ss", part.amount, part.unit))
		}
	}
	if len(parts) == 0 {
		return "less than a day"
	}
	return strings.Join(parts, ", ")
}

// addMonths stops at the end of short months, so January 31 plus one month is
// February 28. Go's own AddDate would continue into March.
func addMonths(start time.Time, months int) time.Time {
	result := start.AddDate(0, months, 0)
	if result.Day() != start.Day() {
		result = result.AddDate(0, 0, -result.Day())
	}
	return result
}
