package provider

import (
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/settings"
)

// The settings of every notification channel type.
//
// This table is written by hand. The API has no machine-readable schema for
// channel settings (the monitor types have one, and theirs are generated):
// the source is the server's own field list (lib/notifications/
// channel-fields.ts) and the description of `config` in the OpenAPI
// document. A channel type or setting added on the server needs an entry
// here. The acceptance test TestAccChannelTypesMatchTheAPI compares the
// table with the settings the API names when it refuses an unknown one.
//
// All settings are strings. Three things the API's list does not say are
// decided here:
//
//   - Secret: the keys the API calls secrets (webhook URLs, tokens, keys).
//     They get the three attributes of package secret and are never read.
//   - The delivery address `server_url` is not a secret to the API, but it
//     masks it on read all the same. It is a plain attribute; the settings
//     engine keeps the configured value when it sees the mask. A webhook's
//     `url` and an ntfy `topic` are treated as secrets: a webhook URL often
//     carries a token, and anyone who knows a public ntfy topic can read it.
//   - Required: what a channel of the type cannot be created without.
var channelTypes = []settings.Type{
	{Name: "discord", Label: "Discord", Fields: []settings.Field{
		channelSecret("webhook_url", "Webhook URL of the Discord channel (Server settings → Integrations → Webhooks)."),
		channelText("username", "Name the messages are posted under. Left out, the webhook's own name."),
		channelText("avatar_url", "URL of the avatar the messages are posted with. Left out, the webhook's own avatar."),
	}},
	{Name: "googlechat", Label: "Google Chat", Fields: []settings.Field{
		channelSecret("webhook_url", "Incoming webhook URL of the Google Chat space."),
	}},
	{Name: "gotify", Label: "Gotify", Fields: []settings.Field{
		channelAddress("server_url", true, "URL of the Gotify server, e.g. `https://gotify.example.com`."),
		channelSecret("app_token", "Token of the Gotify application the messages are sent as (Apps → Create application)."),
	}},
	{Name: "mattermost", Label: "Mattermost", Fields: []settings.Field{
		channelSecret("webhook_url", "Incoming webhook URL of the Mattermost server."),
		channelText("channel", "Channel to post to, e.g. `town-square`. Left out, the webhook's own channel."),
		channelText("username", "Name the messages are posted under. Left out, the webhook's own name."),
	}},
	{Name: "ntfy", Label: "ntfy", Fields: []settings.Field{
		channelSecret("topic", "Topic to publish to. On a public server anyone who knows the topic can read it, so it is treated as a credential: use a name that cannot be guessed."),
		channelAddress("server_url", false, "URL of a self-hosted ntfy server. Left out, `https://ntfy.sh`."),
		{Attr: "token", Key: "token", Kind: settings.KindString, Secret: true,
			Description: "Access token, for a protected topic or a self-hosted server."},
	}},
	{Name: "opsgenie", Label: "Opsgenie", Fields: []settings.Field{
		channelSecret("api_key", "API key of an Opsgenie API integration."),
		channelRegion("Opsgenie"),
	}},
	{Name: "pagerduty", Label: "PagerDuty", Fields: []settings.Field{
		channelSecret("routing_key", "Integration key (routing key) of an Events API v2 integration of the PagerDuty service."),
		channelRegion("PagerDuty"),
	}},
	{Name: "pushbullet", Label: "Pushbullet", Fields: []settings.Field{
		channelSecret("api_key", "Pushbullet access token (Settings → Account → Access tokens)."),
	}},
	{Name: "pushover", Label: "Pushover", Fields: []settings.Field{
		channelSecret("app_token", "API token of the Pushover application."),
		channelRequired("user_key", "Key of the Pushover user or group that receives the notifications."),
	}},
	{Name: "rocketchat", Label: "Rocket.Chat", Fields: []settings.Field{
		channelSecret("webhook_url", "Incoming webhook URL of the Rocket.Chat server."),
		channelText("channel", "Channel to post to, e.g. `#alerts`. Left out, the webhook's own channel."),
		channelText("username", "Name the messages are posted under. Left out, the webhook's own name."),
	}},
	{Name: "slack", Label: "Slack", Fields: []settings.Field{
		channelSecret("webhook_url", "Incoming webhook URL of the Slack app. It decides which Slack channel is posted to."),
	}},
	{Name: "teams", Label: "Microsoft Teams", Fields: []settings.Field{
		channelSecret("webhook_url", "URL of the Teams workflow webhook (\"Post to a channel when a webhook request is received\")."),
	}},
	{Name: "telegram", Label: "Telegram", Fields: []settings.Field{
		channelRequired("chat_id", "ID of the chat the WatchFor bot posts to: a number for a person, a negative number for a group. The bot must have been started in, or added to, that chat."),
	}},
	{Name: "webhook", Label: "Webhook", Fields: []settings.Field{
		channelSecret("url", "URL that receives a POST with the incident as JSON. Treated as a credential, as the API stores it: webhook URLs often carry a token."),
		{Attr: "secret", Key: "secret", Kind: settings.KindString, Secret: true,
			Description: "Secret the request body is signed with (HMAC), so that the receiver can verify the sender."},
	}},
	{Name: "zapier", Label: "Zapier", Fields: []settings.Field{
		channelSecret("webhook_url", "URL of the Zap's \"Catch Hook\" trigger."),
	}},
}

// channelTypeEmail has no settings: it mails the members of the channel's
// contact groups.
const channelTypeEmail = "email"

// channelTypeNames returns every channel type, sorted: the types with
// settings and email.
func channelTypeNames() []string {
	names := []string{channelTypeEmail}
	for _, t := range channelTypes {
		names = append(names, t.Name)
	}
	sort.Strings(names)
	return names
}

func channelType(name string) (settings.Type, bool) {
	for _, t := range channelTypes {
		if t.Name == name {
			return t, true
		}
	}
	return settings.Type{}, false
}

// channelSecret is a credential that a channel of the type cannot be
// without.
func channelSecret(key, description string) settings.Field {
	return settings.Field{Attr: key, Key: key, Kind: settings.KindString, Secret: true, Required: true,
		Description: description + " Required when the channel is created."}
}

// channelRequired is a setting that a channel of the type cannot be without.
// The schema cannot say so for an argument of a block (see package
// settings); the description does, and ValidateConfig checks it.
func channelRequired(key, description string) settings.Field {
	return settings.Field{Attr: key, Key: key, Kind: settings.KindString, Required: true, Description: "Required. " + description}
}

func channelText(key, description string) settings.Field {
	return settings.Field{Attr: key, Key: key, Kind: settings.KindString, Description: description}
}

// channelAddress is a delivery address that the API masks on read without
// treating it as a secret.
func channelAddress(key string, required bool, description string) settings.Field {
	if required {
		description = "Required. " + description
	}
	return settings.Field{Attr: key, Key: key, Kind: settings.KindString, Required: required,
		Description: description + " The API does not return this address (it reads back masked), so a change made outside Terraform is not detected. " +
			"Changing it sends the channel's credentials again: the API never delivers a stored credential to a new address."}
}

func channelRegion(service string) settings.Field {
	return settings.Field{Attr: "region", Key: "region", Kind: settings.KindString, Enum: []string{"us", "eu"},
		Description: "Region of the " + service + " account: `us` (also the global default) or `eu`. Keys are specific to a region."}
}

// channelSettings holds the settings object of every channel type that has
// settings. It is embedded in the resource model; at most one object is
// set, the one named by the channel's type.
type channelSettings struct {
	Discord    types.Object `tfsdk:"discord"`
	Googlechat types.Object `tfsdk:"googlechat"`
	Gotify     types.Object `tfsdk:"gotify"`
	Mattermost types.Object `tfsdk:"mattermost"`
	Ntfy       types.Object `tfsdk:"ntfy"`
	Opsgenie   types.Object `tfsdk:"opsgenie"`
	Pagerduty  types.Object `tfsdk:"pagerduty"`
	Pushbullet types.Object `tfsdk:"pushbullet"`
	Pushover   types.Object `tfsdk:"pushover"`
	Rocketchat types.Object `tfsdk:"rocketchat"`
	Slack      types.Object `tfsdk:"slack"`
	Teams      types.Object `tfsdk:"teams"`
	Telegram   types.Object `tfsdk:"telegram"`
	Webhook    types.Object `tfsdk:"webhook"`
	Zapier     types.Object `tfsdk:"zapier"`
}

// object returns a pointer to the settings object of the named channel
// type, or nil when the type has no settings.
func (s *channelSettings) object(name string) *types.Object {
	switch name {
	case "discord":
		return &s.Discord
	case "googlechat":
		return &s.Googlechat
	case "gotify":
		return &s.Gotify
	case "mattermost":
		return &s.Mattermost
	case "ntfy":
		return &s.Ntfy
	case "opsgenie":
		return &s.Opsgenie
	case "pagerduty":
		return &s.Pagerduty
	case "pushbullet":
		return &s.Pushbullet
	case "pushover":
		return &s.Pushover
	case "rocketchat":
		return &s.Rocketchat
	case "slack":
		return &s.Slack
	case "teams":
		return &s.Teams
	case "telegram":
		return &s.Telegram
	case "webhook":
		return &s.Webhook
	case "zapier":
		return &s.Zapier
	}
	return nil
}
