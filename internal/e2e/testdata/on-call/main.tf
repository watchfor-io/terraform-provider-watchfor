# An on-call schedule with every kind of layer and an escalation policy with
# every kind of target. Used by TestOnCallImport: created, planned (empty),
# imported with a generated configuration, planned again (empty).

variable "name_prefix" {
  type = string
}

variable "member_ids" {
  type = list(string)
}

resource "watchfor_on_call_schedule" "primary" {
  name     = "${var.name_prefix}primary"
  timezone = "America/Argentina/Buenos_Aires"

  layer {
    rotation        = "weekly"
    handoff_time    = "09:30"
    anchor_date     = "2026-01-05"
    participant_ids = var.member_ids
  }

  layer {
    rotation        = "daily"
    handoff_time    = "00:00"
    anchor_date     = "2026-01-05"
    participant_ids = reverse(var.member_ids)

    restrictions {
      days = [6, 7]
    }
  }

  layer {
    rotation        = "custom"
    interval_days   = 3
    handoff_time    = "18:00"
    anchor_date     = "2026-01-06"
    participant_ids = [var.member_ids[0]]

    restrictions {
      start = "18:00"
      end   = "08:00"
      days  = [1, 2, 3, 4, 5]
    }
  }
}

resource "watchfor_notification_channel" "pager" {
  name              = "${var.name_prefix}pager"
  type              = "ntfy"
  enabled           = false
  contact_group_ids = []

  ntfy {
    topic = "${var.name_prefix}pager"
  }
}

resource "watchfor_escalation_policy" "critical" {
  name         = "${var.name_prefix}critical"
  repeat_count = 3

  step {
    wait_minutes = 0

    target {
      schedule_id = watchfor_on_call_schedule.primary.id
    }
  }

  step {
    wait_minutes = 20

    target {
      member_id = var.member_ids[1]
    }

    target {
      channel_id = watchfor_notification_channel.pager.id
    }
  }
}

resource "watchfor_contact_group" "team" {
  name                 = "${var.name_prefix}team"
  escalation_policy_id = watchfor_escalation_policy.critical.id
}

output "ids" {
  value = {
    schedule = tostring(watchfor_on_call_schedule.primary.id)
    policy   = tostring(watchfor_escalation_policy.critical.id)
    group    = watchfor_contact_group.team.id
  }
}
