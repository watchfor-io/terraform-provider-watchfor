variable "on_call_emails" {
  type = list(string)
}

variable "ntfy_topic" {
  type      = string
  sensitive = true
}

data "watchfor_member" "on_call" {
  count = length(var.on_call_emails)
  email = var.on_call_emails[count.index]
}

resource "watchfor_on_call_schedule" "primary" {
  name     = "Primary"
  timezone = "Europe/Vilnius"

  layer {
    rotation        = "weekly"
    handoff_time    = "09:00"
    anchor_date     = "2026-01-05"
    participant_ids = data.watchfor_member.on_call[*].id
  }
}

# A channel as a last resort: the team's phone.
resource "watchfor_notification_channel" "team_phone" {
  name              = "Team phone"
  type              = "ntfy"
  contact_group_ids = []

  ntfy {
    topic = var.ntfy_topic
  }
}

resource "watchfor_escalation_policy" "critical" {
  name         = "Critical"
  repeat_count = 1

  # At once: whoever is on call.
  step {
    wait_minutes = 0

    target {
      schedule_id = watchfor_on_call_schedule.primary.id
    }
  }

  # Ten minutes without an acknowledgement: the team lead, and the team's
  # phone, together.
  step {
    wait_minutes = 10

    target {
      member_id = data.watchfor_member.on_call[0].id
    }

    target {
      channel_id = watchfor_notification_channel.team_phone.id
    }
  }
}

# The policy runs for the incidents of this group.
resource "watchfor_contact_group" "platform" {
  name                 = "Platform on-call"
  escalation_policy_id = watchfor_escalation_policy.critical.id
}
