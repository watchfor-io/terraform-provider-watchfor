# Every channel of the organization.
data "watchfor_notification_channels" "all" {}

# Channels that are switched off.
output "disabled_channels" {
  value = [for c in data.watchfor_notification_channels.all.channels : c.name if !c.enabled]
}

# Channels that deliver for no contact group, and so receive nothing.
output "unrouted_channels" {
  value = [for c in data.watchfor_notification_channels.all.channels : c.name if length(c.contact_group_ids) == 0]
}

# Only the PagerDuty channels.
data "watchfor_notification_channels" "pagerduty" {
  type = "pagerduty"
}
