resource "watchfor_contact" "alex" {
  name  = "Alex Kim"
  email = "alex.kim@example.com"
}

resource "watchfor_contact" "sam" {
  name  = "Sam Rivera"
  email = "sam.rivera@example.com"
}

# contact_ids is the whole member list of the group.
resource "watchfor_contact_group" "platform" {
  name        = "Platform on-call"
  description = "Paged for production incidents."
  contact_ids = [watchfor_contact.alex.id, watchfor_contact.sam.id]
}

# A group is reached through the channels that deliver for it. An email
# channel mails the members of its groups.
resource "watchfor_notification_channel" "platform_mail" {
  name              = "Platform on-call mail"
  type              = "email"
  contact_group_ids = [watchfor_contact_group.platform.id]
}

# The group is notified about this monitor's incidents.
resource "watchfor_heartbeat_monitor" "backup" {
  name                   = "Nightly backup"
  notification_group_ids = [watchfor_contact_group.platform.id]

  settings {
    period_seconds = 86400
    grace_seconds  = 3600
  }
}

# A group that other teams refer to from the dashboard. Destroying it
# removes those references instead of failing.
resource "watchfor_contact_group" "escalation" {
  name          = "Escalation"
  contact_ids   = [watchfor_contact.alex.id]
  force_destroy = true
}
