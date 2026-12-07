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
