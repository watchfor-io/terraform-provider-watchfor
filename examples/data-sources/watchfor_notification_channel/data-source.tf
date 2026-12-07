# The channel every organization starts with: mail to the default contact group.
data "watchfor_notification_channels" "default" {
  is_default = true
}

data "watchfor_notification_channel" "default" {
  id = data.watchfor_notification_channels.default.ids[0]
}

output "default_channel" {
  value = "${data.watchfor_notification_channel.default.name} (${data.watchfor_notification_channel.default.type})"
}

# The contact groups the default channel delivers for.
output "default_channel_groups" {
  value = data.watchfor_notification_channel.default.contact_group_ids
}
