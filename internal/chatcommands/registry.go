// Package chatcommands answers chat commands such as !followage.
package chatcommands

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

// Viewer is the person who typed the command.
type Viewer struct {
	ID   string
	Name string
}

// CommandHandler returns the text that the bot should reply with. The arguments
// are the words after the command: "buy" and "red" for "!checkin buy red".
type CommandHandler func(ctx context.Context, viewer Viewer, arguments []string) (string, error)

type command struct {
	handler  CommandHandler
	cooldown time.Duration
	// perViewer gives every viewer their own cooldown, for commands such as
	// !followage whose answer is different for each viewer.
	perViewer bool
	// lastUsedAt is keyed by viewer ID, or by "" when the cooldown is shared.
	lastUsedAt map[string]time.Time
}

// Registry holds all commands.
type Registry struct {
	mutex    sync.Mutex
	commands map[string]*command
}

func NewRegistry() *Registry {
	return &Registry{commands: make(map[string]*command)}
}

// Add adds a command whose cooldown is shared by all viewers, which keeps
// commands with the same answer for everyone from flooding the chat.
func (registry *Registry) Add(commandName string, cooldown time.Duration, handler CommandHandler) {
	registry.add(commandName, &command{handler: handler, cooldown: cooldown})
}

// AddPerViewer adds a command where each viewer has their own cooldown.
func (registry *Registry) AddPerViewer(commandName string, cooldown time.Duration, handler CommandHandler) {
	registry.add(commandName, &command{handler: handler, cooldown: cooldown, perViewer: true})
}

func (registry *Registry) add(commandName string, newCommand *command) {
	newCommand.lastUsedAt = make(map[string]time.Time)
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.commands[strings.ToLower(commandName)] = newCommand
}

// Has reports whether a command exists, ignoring upper/lower case.
func (registry *Registry) Has(commandName string) bool {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	_, exists := registry.commands[strings.ToLower(commandName)]
	return exists
}

// AddText adds a command that always gives the same reply.
func (registry *Registry) AddText(commandName string, cooldown time.Duration, reply string) {
	registry.Add(commandName, cooldown, func(context.Context, Viewer, []string) (string, error) {
		return reply, nil
	})
}

// Run executes the command in a chat message. It returns an empty reply if the
// message is not a known command, or if the command is still cooling down.
func (registry *Registry) Run(ctx context.Context, messageText string, viewer Viewer) (string, error) {
	words := strings.Fields(messageText)
	if len(words) == 0 {
		return "", nil
	}
	claim := registry.claimCommand(strings.ToLower(words[0]), viewer.ID)
	if claim == nil {
		return "", nil
	}
	reply, err := claim.command.handler(ctx, viewer, words[1:])
	if err != nil {
		registry.undoClaim(claim)
	}
	return reply, err
}

// commandClaim holds what is needed to undo a cooldown.
type commandClaim struct {
	command     *command
	cooldownKey string
	previousUse time.Time
	claimedAt   time.Time
}

// undoClaim lets a command be used again right away after it failed, because
// nobody got an answer. A newer use of the command is left alone.
func (registry *Registry) undoClaim(claim *commandClaim) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	if claim.command.lastUsedAt[claim.cooldownKey].Equal(claim.claimedAt) {
		claim.command.lastUsedAt[claim.cooldownKey] = claim.previousUse
	}
}

// claimCommand starts the cooldown and returns the claim, or returns nil if
// the command does not exist or is still cooling down.
func (registry *Registry) claimCommand(commandName, viewerID string) *commandClaim {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()

	foundCommand, exists := registry.commands[commandName]
	if !exists {
		return nil
	}
	cooldownKey := ""
	if foundCommand.perViewer {
		cooldownKey = viewerID
	}
	previousUse := foundCommand.lastUsedAt[cooldownKey]
	if time.Since(previousUse) < foundCommand.cooldown {
		return nil
	}

	// Forget viewers whose cooldown is over, so the map does not keep growing.
	for key, usedAt := range foundCommand.lastUsedAt {
		if time.Since(usedAt) >= foundCommand.cooldown {
			delete(foundCommand.lastUsedAt, key)
		}
	}
	claimedAt := time.Now()
	foundCommand.lastUsedAt[cooldownKey] = claimedAt
	return &commandClaim{command: foundCommand, cooldownKey: cooldownKey, previousUse: previousUse, claimedAt: claimedAt}
}

// Names returns all command names in alphabetical order.
func (registry *Registry) Names() []string {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()

	names := make([]string, 0, len(registry.commands))
	for commandName := range registry.commands {
		names = append(names, commandName)
	}
	slices.Sort(names)
	return names
}
