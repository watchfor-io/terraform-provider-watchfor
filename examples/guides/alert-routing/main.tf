variable "slack_webhook_url" {
  type      = string
  sensitive = true
}

variable "ntfy_topic" {
  type      = string
  sensitive = true
}

data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Who: two people, and the group they are on call in.
resource "watchfor_contact" "maria" {
  name  = "Maria Lopez"
  email = "maria.lopez@example.com"
}

resource "watchfor_contact" "jonas" {
  name  = "Jonas Berg"
  email = "jonas.berg@example.com"
}

resource "watchfor_contact_group" "platform" {
  name        = "Platform team"
  contact_ids = [watchfor_contact.maria.id, watchfor_contact.jonas.id]
}

# How the group is reached. Mail to its members, for every incident.
resource "watchfor_notification_channel" "mail" {
  name              = "Platform mail"
  type              = "email"
  contact_group_ids = [watchfor_contact_group.platform.id]
}

# The team's Slack channel, for every incident.
resource "watchfor_notification_channel" "slack" {
  name              = "Platform alerts"
  type              = "slack"
  contact_group_ids = [watchfor_contact_group.platform.id]

  slack {
    webhook_url_wo         = var.slack_webhook_url
    webhook_url_wo_version = 1
  }
}

# Push notifications to the on-call phone, for critical incidents only.
resource "watchfor_notification_channel" "phone" {
  name              = "On-call phone"
  type              = "ntfy"
  contact_group_ids = [watchfor_contact_group.platform.id]
  severity_filter   = ["critical"]

  ntfy {
    topic = var.ntfy_topic
  }
}

# What is watched, and which group hears about it.
resource "watchfor_http_monitor" "checkout" {
  name                   = "Checkout API"
  target                 = "https://shop.example.com/api/health"
  locations              = data.watchfor_locations.europe.ids
  notification_group_ids = [watchfor_contact_group.platform.id]
}

# When an incident opens. The monitor's own "down" rule is critical and
# reaches all three channels. This rule is a warning: mail and Slack only.
resource "watchfor_alert_rule" "slow" {
  monitor_id      = watchfor_http_monitor.checkout.id
  name            = "Checkout API is slow"
  metric          = "response_time"
  operator        = ">"
  value           = "1500"
  severity        = "warning"
  duration_window = 300
}
