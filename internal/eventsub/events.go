package eventsub

// These structs hold only the fields the bot uses. Twitch sends more, see
// https://dev.twitch.tv/docs/eventsub/eventsub-subscription-types/

type ChatMessage struct {
	MessageID   string `json:"message_id"`
	ChatterID   string `json:"chatter_user_id"`
	ChatterName string `json:"chatter_user_name"`
	Color       string `json:"color"` // Empty if the chatter never picked one.
	Message     struct {
		Text      string            `json:"text"`
		Fragments []MessageFragment `json:"fragments"`
	} `json:"message"`
	// Only filled in during a shared chat session with other channels.
	SourceBroadcasterID string `json:"source_broadcaster_user_id"`
}

// MessageFragment is a piece of a message: normal text, an emote, a mention...
type MessageFragment struct {
	Text  string `json:"text"`
	Emote *struct {
		ID string `json:"id"`
	} `json:"emote"` // nil if this fragment is not an emote.
}

type RewardRedemption struct {
	ViewerID   string `json:"user_id"`
	ViewerName string `json:"user_name"`
	// "unfulfilled" while it waits in the reward queue, then "fulfilled" or
	// "canceled". Rewards that skip the queue arrive as "fulfilled".
	Status string `json:"status"`
	Reward struct {
		Title string `json:"title"`
	} `json:"reward"`
}

type MessageDeleted struct {
	MessageID string `json:"message_id"`
}

// ViewerMessagesCleared is sent when a viewer is timed out or banned.
type ViewerMessagesCleared struct {
	ViewerID string `json:"target_user_id"`
}
