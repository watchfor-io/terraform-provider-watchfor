# A notification channel of every type, with every setting of the type.
# Used by TestAllChannelTypes: created, planned (empty), imported with a
# generated configuration, planned again (empty).
#
# The channels are switched off and deliver for no contact group (email
# cannot be without one): nothing is sent to the made-up addresses.

variable "name_prefix" {
  type = string
}

# Part of every address: the API refuses a second channel for the same
# address, contact groups and severities.
variable "unique" {
  type = string
}

locals {
  secret = "tf-acc-not-a-real-secret-${var.unique}"
}

resource "watchfor_notification_channel" "discord" {
  name              = "${var.name_prefix}discord"
  type              = "discord"
  enabled           = false
  contact_group_ids = []

  discord {
    webhook_url_wo         = "https://discord.com/api/webhooks/1/${local.secret}"
    webhook_url_wo_version = 1
    username               = "WatchFor"
    avatar_url             = "https://example.com/avatar.png"
  }
}

resource "watchfor_notification_channel" "email" {
  name            = "${var.name_prefix}email"
  type            = "email"
  enabled         = false
  severity_filter = ["critical"]
}

resource "watchfor_notification_channel" "googlechat" {
  name              = "${var.name_prefix}googlechat"
  type              = "googlechat"
  enabled           = false
  contact_group_ids = []

  googlechat {
    webhook_url_wo         = "https://chat.googleapis.com/v1/spaces/${local.secret}/messages"
    webhook_url_wo_version = 1
  }
}

resource "watchfor_notification_channel" "gotify" {
  name              = "${var.name_prefix}gotify"
  type              = "gotify"
  enabled           = false
  contact_group_ids = []

  gotify {
    server_url           = "https://gotify.example.com/${var.unique}"
    app_token_wo         = local.secret
    app_token_wo_version = 1
  }
}

resource "watchfor_notification_channel" "mattermost" {
  name              = "${var.name_prefix}mattermost"
  type              = "mattermost"
  enabled           = false
  contact_group_ids = []

  mattermost {
    webhook_url_wo         = "https://mattermost.example.com/hooks/${local.secret}"
    webhook_url_wo_version = 1
    channel                = "town-square"
    username               = "WatchFor"
  }
}

resource "watchfor_notification_channel" "ntfy" {
  name              = "${var.name_prefix}ntfy"
  type              = "ntfy"
  enabled           = false
  contact_group_ids = []

  ntfy {
    topic            = "tf-acc-${var.unique}"
    server_url       = "https://ntfy.example.com"
    token_wo         = local.secret
    token_wo_version = 1
  }
}

resource "watchfor_notification_channel" "opsgenie" {
  name              = "${var.name_prefix}opsgenie"
  type              = "opsgenie"
  enabled           = false
  contact_group_ids = []

  opsgenie {
    api_key_wo         = local.secret
    api_key_wo_version = 1
    region             = "eu"
  }
}

resource "watchfor_notification_channel" "pagerduty" {
  name              = "${var.name_prefix}pagerduty"
  type              = "pagerduty"
  enabled           = false
  contact_group_ids = []
  severity_filter   = ["critical"]

  pagerduty {
    routing_key_wo         = local.secret
    routing_key_wo_version = 1
    region                 = "us"
  }
}

resource "watchfor_notification_channel" "pushbullet" {
  name              = "${var.name_prefix}pushbullet"
  type              = "pushbullet"
  enabled           = false
  contact_group_ids = []

  pushbullet {
    api_key_wo         = local.secret
    api_key_wo_version = 1
  }
}

resource "watchfor_notification_channel" "pushover" {
  name              = "${var.name_prefix}pushover"
  type              = "pushover"
  enabled           = false
  contact_group_ids = []

  pushover {
    app_token_wo         = local.secret
    app_token_wo_version = 1
    user_key             = "u${var.unique}"
  }
}

resource "watchfor_notification_channel" "rocketchat" {
  name              = "${var.name_prefix}rocketchat"
  type              = "rocketchat"
  enabled           = false
  contact_group_ids = []

  rocketchat {
    webhook_url_wo         = "https://rocketchat.example.com/hooks/${local.secret}"
    webhook_url_wo_version = 1
    channel                = "#alerts"
    username               = "WatchFor"
  }
}

resource "watchfor_notification_channel" "slack" {
  name              = "${var.name_prefix}slack"
  type              = "slack"
  enabled           = false
  contact_group_ids = []

  slack {
    webhook_url_wo         = "https://hooks.slack.com/services/T000/B000/${local.secret}"
    webhook_url_wo_version = 1
  }
}

resource "watchfor_notification_channel" "teams" {
  name              = "${var.name_prefix}teams"
  type              = "teams"
  enabled           = false
  contact_group_ids = []

  teams {
    webhook_url_wo         = "https://prod-00.westeurope.logic.azure.com/workflows/${local.secret}"
    webhook_url_wo_version = 1
  }
}

resource "watchfor_notification_channel" "telegram" {
  name              = "${var.name_prefix}telegram"
  type              = "telegram"
  enabled           = false
  contact_group_ids = []

  telegram {
    chat_id = "-1001234567890"
  }
}

resource "watchfor_notification_channel" "webhook" {
  name              = "${var.name_prefix}webhook"
  type              = "webhook"
  enabled           = false
  contact_group_ids = []

  webhook {
    url               = "https://hooks.example.com/${var.unique}"
    secret_wo         = local.secret
    secret_wo_version = 1
  }
}

resource "watchfor_notification_channel" "zapier" {
  name              = "${var.name_prefix}zapier"
  type              = "zapier"
  enabled           = false
  contact_group_ids = []

  zapier {
    webhook_url_wo         = "https://hooks.zapier.com/hooks/catch/1/${local.secret}"
    webhook_url_wo_version = 1
  }
}

output "channel_ids" {
  value = {
    discord    = watchfor_notification_channel.discord.id
    email      = watchfor_notification_channel.email.id
    googlechat = watchfor_notification_channel.googlechat.id
    gotify     = watchfor_notification_channel.gotify.id
    mattermost = watchfor_notification_channel.mattermost.id
    ntfy       = watchfor_notification_channel.ntfy.id
    opsgenie   = watchfor_notification_channel.opsgenie.id
    pagerduty  = watchfor_notification_channel.pagerduty.id
    pushbullet = watchfor_notification_channel.pushbullet.id
    pushover   = watchfor_notification_channel.pushover.id
    rocketchat = watchfor_notification_channel.rocketchat.id
    slack      = watchfor_notification_channel.slack.id
    teams      = watchfor_notification_channel.teams.id
    telegram   = watchfor_notification_channel.telegram.id
    webhook    = watchfor_notification_channel.webhook.id
    zapier     = watchfor_notification_channel.zapier.id
  }
}
