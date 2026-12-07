variable "slack_webhook_url" {
  type      = string
  sensitive = true
}

resource "watchfor_notification_channel" "slack" {
  name = "Platform alerts"
  type = "slack"

  slack {
    webhook_url_wo         = var.slack_webhook_url
    webhook_url_wo_version = 1
  }
}

# Declared once per organization. Destroying it leaves the default where it is.
resource "watchfor_default_notification_channel" "this" {
  channel_id = watchfor_notification_channel.slack.id
}
