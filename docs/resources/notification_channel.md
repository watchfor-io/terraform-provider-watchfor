---
page_title: "watchfor_notification_channel Resource - WatchFor"
subcategory: ""
description: |-
  A notification channel: where incidents are delivered (Slack, email, PagerDuty, a webhook, …).
  A channel delivers for contact groups. A monitor notifies its contact groups (notification_group_ids), and every enabled channel of those groups receives the incident: contact_group_ids is the alert route. The Alert routing ../guides/alert-routing.md guide shows the whole chain.
  The settings of the channel's type go in the block of the same name (slack { … } for type = "slack"); email has none. Credentials are never read back from the API. See State and secrets ../guides/state-and-secrets.md.
---

# watchfor_notification_channel (Resource)

A notification channel: where incidents are delivered (Slack, email, PagerDuty, a webhook, …).

A channel delivers for contact groups. A monitor notifies its contact groups (`notification_group_ids`), and every enabled channel of those groups receives the incident: `contact_group_ids` is the alert route. The [Alert routing](../guides/alert-routing.md) guide shows the whole chain.

The settings of the channel's type go in the block of the same name (`slack { … }` for `type = "slack"`); `email` has none. Credentials are never read back from the API. See [State and secrets](../guides/state-and-secrets.md).

## Example Usage

```terraform
variable "slack_webhook_url" {
  type      = string
  sensitive = true
}

variable "pagerduty_routing_key" {
  type      = string
  sensitive = true
}

variable "webhook_url" {
  type = string
}

variable "webhook_secret" {
  type      = string
  sensitive = true
}

# Slack, for the organization's default contact group. The webhook URL is
# write-only: it is sent to the API and never stored in the state.
resource "watchfor_notification_channel" "slack" {
  name = "Platform alerts"
  type = "slack"

  slack {
    webhook_url_wo         = var.slack_webhook_url
    webhook_url_wo_version = 1
  }
}

# PagerDuty, for critical incidents only.
resource "watchfor_notification_channel" "pagerduty" {
  name            = "On-call paging"
  type            = "pagerduty"
  severity_filter = ["critical"]

  pagerduty {
    routing_key_wo         = var.pagerduty_routing_key
    routing_key_wo_version = 1
    region                 = "eu"
  }
}

# A webhook with a signing secret. Changing `url` sends the secret again by
# itself: the API never delivers a stored secret to a new address.
resource "watchfor_notification_channel" "webhook" {
  name = "Incident webhook"
  type = "webhook"

  webhook {
    url               = var.webhook_url
    secret_wo         = var.webhook_secret
    secret_wo_version = 1
  }
}

# Email has no settings: it mails the members of the channel's contact groups.
resource "watchfor_notification_channel" "email" {
  name = "Team mail"
  type = "email"
}
```

## Routing

`contact_group_ids` is the alert route. A monitor notifies its contact groups, and every enabled channel that delivers for one of those groups receives the incident, filtered by `severity_filter`.

| `contact_group_ids` | Result |
| --- | --- |
| left out | A new channel is linked to the organization's default contact group. An existing channel keeps its groups. |
| a list of IDs | Exactly these groups. |
| `[]` | No group. The channel receives nothing, and the API says so in a warning. Not possible for `email`. |

## Credentials and delivery addresses

The API never returns a credential of a channel, and it masks the delivery addresses `url` (webhook) and `server_url` (ntfy, gotify) the same way. The provider does not read them: what the state holds is what the configuration set.

Every credential has three attributes, shown here for `webhook_url`:

| Attribute | Purpose |
| --- | --- |
| `webhook_url_wo` | The credential, write-only: sent to the API during apply, never written to the plan or the state. |
| `webhook_url_wo_version` | A number you change to send `webhook_url_wo` again. |
| `webhook_url` | The credential, sensitive and stored in the state. |

- A new value of a write-only attribute is not a change by itself. Change the version (1 → 2) to send it, for example after rotating the credential.
- **A changed setting sends the credentials again**, without a version change. The API requires it: it refuses to deliver a stored credential to a new address (`server_url`, `url`), and answers such a change without the credential with "changing where this channel delivers needs its secret again". The provider sends every credential of the block together with any changed setting, also a write-only one, so this never fails for a channel whose credentials are in the configuration.
- A credential that the type cannot be without (`webhook_url` of `slack`, `routing_key` of `pagerduty`, …) must be set when the channel is created. An imported channel keeps the credential it has on the server until the configuration sets one.
- A change of an address or a credential made outside Terraform is not detected: there is nothing to compare with.

See [State and secrets](../guides/state-and-secrets.md).

## The default channel

An organization always has exactly one default channel, and the default channel cannot be deleted. `is_default` says whether this channel is it, and is read-only.

Which channel is the default is a setting of the organization, not of a channel: use [`watchfor_default_notification_channel`](default_notification_channel.md). To destroy the channel that is the default, point that resource at another channel first, apply, and destroy the channel in a second step. Destroying it while it is the default fails with the API's conflict and this explanation.

## Conflicts and limits

The API refuses a channel with `409 Conflict` in three cases. The provider reports each with the API's own message, which names the other channel:

| Case | What to do |
| --- | --- |
| Another channel of the same type has the same name (case is ignored). | Choose another name, or import the existing channel: the message contains its ID. |
| Another `webhook` channel has the same `url`, contact groups and severities. It would notify twice. | Change `url`, `contact_group_ids` or `severity_filter`, or remove one of the two. With different groups or severities the channel is saved with a warning. |
| The channel is the default and is being deleted. | Move the default first; see above. |

An organization can have 100 channels; the next one is refused with `403`.

## Warnings

A channel can be saved in a state in which it delivers nothing: not linked to a contact group, or switched off. The API reports that with the saved channel, and the provider shows it as a warning of the apply. The same goes for a `webhook` channel whose `url` another channel uses too. The warning repeats on every apply that changes the channel until the cause is gone.

The API can compare only the `url` of `webhook` channels. The webhook URLs of Slack, Discord, Teams and the like are credentials, stored encrypted: two such channels with the same URL are not detected.

## Testing a channel

On Terraform 1.14 and later, the action [`watchfor_send_test_notification`](../actions/send_test_notification.md) sends a test notification when a channel is created, and fails the apply when the receiving service refuses it.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `name` (String) Name of the channel, 1–100 characters. Unique among the channels of the same type in the organization, ignoring case: a second one is refused with a conflict.
- `type` (String) Channel type. One of: `discord`, `email`, `googlechat`, `gotify`, `mattermost`, `ntfy`, `opsgenie`, `pagerduty`, `pushbullet`, `pushover`, `rocketchat`, `slack`, `teams`, `telegram`, `webhook`, `zapier`. Changing it replaces the channel.

### Optional

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `contact_group_ids` (Set of String) IDs of the contact groups the channel delivers for. Left out, a new channel is linked to the organization's default contact group. An empty set links no group: the channel then receives nothing, and the API says so in a warning. An `email` channel needs at least one group: it mails the members of its groups.
- `discord` (Block, Optional) Settings of a `discord` channel (Discord). Valid only with `type = "discord"`. (see [below for nested schema](#nestedblock--discord))
- `enabled` (Boolean) Whether the channel delivers. `false` keeps its settings and delivers nothing. Left out, the channel keeps the state it has (a new channel is on).
- `googlechat` (Block, Optional) Settings of a `googlechat` channel (Google Chat). Valid only with `type = "googlechat"`. (see [below for nested schema](#nestedblock--googlechat))
- `gotify` (Block, Optional) Settings of a `gotify` channel (Gotify). Valid only with `type = "gotify"`. (see [below for nested schema](#nestedblock--gotify))
- `mattermost` (Block, Optional) Settings of a `mattermost` channel (Mattermost). Valid only with `type = "mattermost"`. (see [below for nested schema](#nestedblock--mattermost))
- `ntfy` (Block, Optional) Settings of a `ntfy` channel (ntfy). Valid only with `type = "ntfy"`. (see [below for nested schema](#nestedblock--ntfy))
- `opsgenie` (Block, Optional) Settings of a `opsgenie` channel (Opsgenie). Valid only with `type = "opsgenie"`. (see [below for nested schema](#nestedblock--opsgenie))
- `pagerduty` (Block, Optional) Settings of a `pagerduty` channel (PagerDuty). Valid only with `type = "pagerduty"`. (see [below for nested schema](#nestedblock--pagerduty))
- `pushbullet` (Block, Optional) Settings of a `pushbullet` channel (Pushbullet). Valid only with `type = "pushbullet"`. (see [below for nested schema](#nestedblock--pushbullet))
- `pushover` (Block, Optional) Settings of a `pushover` channel (Pushover). Valid only with `type = "pushover"`. (see [below for nested schema](#nestedblock--pushover))
- `rocketchat` (Block, Optional) Settings of a `rocketchat` channel (Rocket.Chat). Valid only with `type = "rocketchat"`. (see [below for nested schema](#nestedblock--rocketchat))
- `severity_filter` (Set of String) Which incident severities the channel delivers: `critical`, `warning`, or both. Left out, a new channel delivers both.
- `slack` (Block, Optional) Settings of a `slack` channel (Slack). Valid only with `type = "slack"`. (see [below for nested schema](#nestedblock--slack))
- `teams` (Block, Optional) Settings of a `teams` channel (Microsoft Teams). Valid only with `type = "teams"`. (see [below for nested schema](#nestedblock--teams))
- `telegram` (Block, Optional) Settings of a `telegram` channel (Telegram). Valid only with `type = "telegram"`. (see [below for nested schema](#nestedblock--telegram))
- `webhook` (Block, Optional) Settings of a `webhook` channel (Webhook). Valid only with `type = "webhook"`. (see [below for nested schema](#nestedblock--webhook))
- `zapier` (Block, Optional) Settings of a `zapier` channel (Zapier). Valid only with `type = "zapier"`. (see [below for nested schema](#nestedblock--zapier))

### Read-Only

- `created_at` (String) When the channel was created (RFC 3339, UTC).
- `id` (Number) ID of the channel. A whole number, unlike the UUIDs of other objects.
- `is_default` (Boolean) Whether this is the organization's default channel. Read-only: the default is chosen with [`watchfor_default_notification_channel`](default_notification_channel.md). The default channel cannot be deleted.

<a id="nestedblock--discord"></a>
### Nested Schema for `discord`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `avatar_url` (String) URL of the avatar the messages are posted with. Left out, the webhook's own avatar.
- `username` (String) Name the messages are posted under. Left out, the webhook's own name.
- `webhook_url` (String, Sensitive) Webhook URL of the Discord channel (Server settings → Integrations → Webhooks). Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `webhook_url_wo` instead. Conflicts with `webhook_url_wo`.
- `webhook_url_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Webhook URL of the Discord channel (Server settings → Integrations → Webhooks). Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `webhook_url_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `webhook_url_wo_version`.
- `webhook_url_wo_version` (Number) Change this number to send `webhook_url_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `webhook_url_wo`.


<a id="nestedblock--googlechat"></a>
### Nested Schema for `googlechat`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `webhook_url` (String, Sensitive) Incoming webhook URL of the Google Chat space. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `webhook_url_wo` instead. Conflicts with `webhook_url_wo`.
- `webhook_url_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Incoming webhook URL of the Google Chat space. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `webhook_url_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `webhook_url_wo_version`.
- `webhook_url_wo_version` (Number) Change this number to send `webhook_url_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `webhook_url_wo`.


<a id="nestedblock--gotify"></a>
### Nested Schema for `gotify`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `app_token` (String, Sensitive) Token of the Gotify application the messages are sent as (Apps → Create application). Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `app_token_wo` instead. Conflicts with `app_token_wo`.
- `app_token_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Token of the Gotify application the messages are sent as (Apps → Create application). Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `app_token_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `app_token_wo_version`.
- `app_token_wo_version` (Number) Change this number to send `app_token_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `app_token_wo`.
- `server_url` (String) Required. URL of the Gotify server, e.g. `https://gotify.example.com`. The API does not return this address (it reads back masked), so a change made outside Terraform is not detected. Changing it sends the channel's credentials again: the API never delivers a stored credential to a new address.


<a id="nestedblock--mattermost"></a>
### Nested Schema for `mattermost`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `channel` (String) Channel to post to, e.g. `town-square`. Left out, the webhook's own channel.
- `username` (String) Name the messages are posted under. Left out, the webhook's own name.
- `webhook_url` (String, Sensitive) Incoming webhook URL of the Mattermost server. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `webhook_url_wo` instead. Conflicts with `webhook_url_wo`.
- `webhook_url_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Incoming webhook URL of the Mattermost server. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `webhook_url_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `webhook_url_wo_version`.
- `webhook_url_wo_version` (Number) Change this number to send `webhook_url_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `webhook_url_wo`.


<a id="nestedblock--ntfy"></a>
### Nested Schema for `ntfy`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `server_url` (String) URL of a self-hosted ntfy server. Left out, `https://ntfy.sh`. The API does not return this address (it reads back masked), so a change made outside Terraform is not detected. Changing it sends the channel's credentials again: the API never delivers a stored credential to a new address.
- `token` (String, Sensitive) Access token, for a protected topic or a self-hosted server. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `token_wo` instead. Conflicts with `token_wo`.
- `token_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Access token, for a protected topic or a self-hosted server. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `token_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `token_wo_version`.
- `token_wo_version` (Number) Change this number to send `token_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `token_wo`.
- `topic` (String, Sensitive) Topic to publish to. On a public server anyone who knows the topic can read it, so it is treated as a credential: use a name that cannot be guessed. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `topic_wo` instead. Conflicts with `topic_wo`.
- `topic_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Topic to publish to. On a public server anyone who knows the topic can read it, so it is treated as a credential: use a name that cannot be guessed. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `topic_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `topic_wo_version`.
- `topic_wo_version` (Number) Change this number to send `topic_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `topic_wo`.


<a id="nestedblock--opsgenie"></a>
### Nested Schema for `opsgenie`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `api_key` (String, Sensitive) API key of an Opsgenie API integration. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `api_key_wo` instead. Conflicts with `api_key_wo`.
- `api_key_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) API key of an Opsgenie API integration. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `api_key_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `api_key_wo_version`.
- `api_key_wo_version` (Number) Change this number to send `api_key_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `api_key_wo`.
- `region` (String) Region of the Opsgenie account: `us` (also the global default) or `eu`. Keys are specific to a region.


<a id="nestedblock--pagerduty"></a>
### Nested Schema for `pagerduty`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `region` (String) Region of the PagerDuty account: `us` (also the global default) or `eu`. Keys are specific to a region.
- `routing_key` (String, Sensitive) Integration key (routing key) of an Events API v2 integration of the PagerDuty service. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `routing_key_wo` instead. Conflicts with `routing_key_wo`.
- `routing_key_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Integration key (routing key) of an Events API v2 integration of the PagerDuty service. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `routing_key_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `routing_key_wo_version`.
- `routing_key_wo_version` (Number) Change this number to send `routing_key_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `routing_key_wo`.


<a id="nestedblock--pushbullet"></a>
### Nested Schema for `pushbullet`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `api_key` (String, Sensitive) Pushbullet access token (Settings → Account → Access tokens). Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `api_key_wo` instead. Conflicts with `api_key_wo`.
- `api_key_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Pushbullet access token (Settings → Account → Access tokens). Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `api_key_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `api_key_wo_version`.
- `api_key_wo_version` (Number) Change this number to send `api_key_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `api_key_wo`.


<a id="nestedblock--pushover"></a>
### Nested Schema for `pushover`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `app_token` (String, Sensitive) API token of the Pushover application. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `app_token_wo` instead. Conflicts with `app_token_wo`.
- `app_token_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) API token of the Pushover application. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `app_token_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `app_token_wo_version`.
- `app_token_wo_version` (Number) Change this number to send `app_token_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `app_token_wo`.
- `user_key` (String) Required. Key of the Pushover user or group that receives the notifications.


<a id="nestedblock--rocketchat"></a>
### Nested Schema for `rocketchat`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `channel` (String) Channel to post to, e.g. `#alerts`. Left out, the webhook's own channel.
- `username` (String) Name the messages are posted under. Left out, the webhook's own name.
- `webhook_url` (String, Sensitive) Incoming webhook URL of the Rocket.Chat server. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `webhook_url_wo` instead. Conflicts with `webhook_url_wo`.
- `webhook_url_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Incoming webhook URL of the Rocket.Chat server. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `webhook_url_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `webhook_url_wo_version`.
- `webhook_url_wo_version` (Number) Change this number to send `webhook_url_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `webhook_url_wo`.


<a id="nestedblock--slack"></a>
### Nested Schema for `slack`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `webhook_url` (String, Sensitive) Incoming webhook URL of the Slack app. It decides which Slack channel is posted to. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `webhook_url_wo` instead. Conflicts with `webhook_url_wo`.
- `webhook_url_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Incoming webhook URL of the Slack app. It decides which Slack channel is posted to. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `webhook_url_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `webhook_url_wo_version`.
- `webhook_url_wo_version` (Number) Change this number to send `webhook_url_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `webhook_url_wo`.


<a id="nestedblock--teams"></a>
### Nested Schema for `teams`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `webhook_url` (String, Sensitive) URL of the Teams workflow webhook ("Post to a channel when a webhook request is received"). Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `webhook_url_wo` instead. Conflicts with `webhook_url_wo`.
- `webhook_url_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) URL of the Teams workflow webhook ("Post to a channel when a webhook request is received"). Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `webhook_url_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `webhook_url_wo_version`.
- `webhook_url_wo_version` (Number) Change this number to send `webhook_url_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `webhook_url_wo`.


<a id="nestedblock--telegram"></a>
### Nested Schema for `telegram`

Optional:

- `chat_id` (String) Required. ID of the chat the WatchFor bot posts to: a number for a person, a negative number for a group. The bot must have been started in, or added to, that chat.


<a id="nestedblock--webhook"></a>
### Nested Schema for `webhook`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `secret` (String, Sensitive) Secret the request body is signed with (HMAC), so that the receiver can verify the sender. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `secret_wo` instead. Conflicts with `secret_wo`.
- `secret_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Secret the request body is signed with (HMAC), so that the receiver can verify the sender. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `secret_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `secret_wo_version`.
- `secret_wo_version` (Number) Change this number to send `secret_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `secret_wo`.
- `url` (String, Sensitive) URL that receives a POST with the incident as JSON. Treated as a credential, as the API stores it: webhook URLs often carry a token. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `url_wo` instead. Conflicts with `url_wo`.
- `url_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) URL that receives a POST with the incident as JSON. Treated as a credential, as the API stores it: webhook URLs often carry a token. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `url_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `url_wo_version`.
- `url_wo_version` (Number) Change this number to send `url_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `url_wo`.


<a id="nestedblock--zapier"></a>
### Nested Schema for `zapier`

Optional:

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `webhook_url` (String, Sensitive) URL of the Zap's "Catch Hook" trigger. Required when the channel is created. The API never returns it, so a change made outside Terraform is not detected. The value is stored in the Terraform state; with Terraform 1.11 or later use `webhook_url_wo` instead. Conflicts with `webhook_url_wo`.
- `webhook_url_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) URL of the Zap's "Catch Hook" trigger. Required when the channel is created. Write-only: sent to the API and never stored in the plan or the state (needs Terraform 1.11 or later). It is sent when the resource is created, when `webhook_url_wo_version` changes, and again whenever the API asks for the credential to be re-entered. Requires `webhook_url_wo_version`.
- `webhook_url_wo_version` (Number) Change this number to send `webhook_url_wo` again, for example after rotating the credential. The number itself has no meaning. Requires `webhook_url_wo`.

## Import

A channel is imported by its ID, a whole number. It is in the address of the channel's page in the dashboard, in `GET /notification-channels`, and in the `watchfor_notification_channels` data source.

In Terraform v1.5.0 and later, the [`import` block](https://developer.hashicorp.com/terraform/language/import) can be used with the `id` attribute, for example:

```terraform
import {
  to = watchfor_notification_channel.slack
  id = "500"
}
```

In Terraform v1.12.0 and later, and OpenTofu 1.12 and later, the `import` block can be used with the `identity` attribute instead, for example:

```terraform
import {
  to = watchfor_notification_channel.slack
  identity = {
    id = 500
  }
}
```

<!-- schema generated by tfplugindocs -->
### Identity Schema

#### Required

- `id` (Number) ID of the notification channel.

#### Optional

- `organization_id` (String) ID of the organization the object belongs to (UUID). Left out on import, the provider's organization; an import with another organization is refused.

The [`terraform import` command](https://developer.hashicorp.com/terraform/cli/commands/import) can be used, for example:

```shell
# A notification channel is imported by its ID, a whole number.
terraform import watchfor_notification_channel.slack 500
```

After an import the credentials (including a webhook's `url` and an ntfy `topic`) are not in the state and stay as they are on the server; a `server_url` is imported as the literal `__redacted__`, which the API reads as "keep what is stored". Configuration written by `terraform plan -generate-config-out` is valid as it is and changes nothing. Add the credentials, and replace `__redacted__` with the real address, when you want Terraform to manage them: that apply sends them.
