# The organization's default group: the one new monitors notify.
data "watchfor_contact_group" "default" {
  default = true
}

# A monitor that notifies the default group, written out.
resource "watchfor_heartbeat_monitor" "certificate_renewal" {
  name                   = "Certificate renewal job"
  notification_group_ids = [data.watchfor_contact_group.default.id]

  settings {
    period_seconds = 86400
  }
}

output "default_group_members" {
  value = [for m in data.watchfor_contact_group.default.members : m.name]
}
