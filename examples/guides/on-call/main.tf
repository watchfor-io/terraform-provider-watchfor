variable "on_call_emails" {
  type        = list(string)
  description = "Email addresses of the people who take turns, in rotation order. Each has an account in the organization."
}

variable "slack_webhook_url" {
  type      = string
  sensitive = true
}

data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# 1. The people. On-call works with members of the organization (people
#    with an account), looked up by email.
data "watchfor_member" "on_call" {
  count = length(var.on_call_emails)
  email = var.on_call_emails[count.index]
}

# 2. Who is on call when: a week each, handing over on Monday at 09:00.
resource "watchfor_on_call_schedule" "platform" {
  name     = "Platform"
  timezone = "Europe/Vilnius"

  layer {
    rotation        = "weekly"
    handoff_time    = "09:00"
    anchor_date     = "2026-01-05"
    participant_ids = data.watchfor_member.on_call[*].id
  }
}

# 3. Who is paged, and in which order.
resource "watchfor_escalation_policy" "platform" {
  name         = "Platform incidents"
  repeat_count = 2

  # At once: whoever is on call.
  step {
    wait_minutes = 0

    target {
      schedule_id = watchfor_on_call_schedule.platform.id
    }
  }

  # No acknowledgement after 15 minutes: the first person of the list as
  # well, whoever is on call.
  step {
    wait_minutes = 15

    target {
      member_id = data.watchfor_member.on_call[0].id
    }
  }
}

# 4. The contact group ties it together: its incidents start the policy.
resource "watchfor_contact_group" "platform" {
  name                 = "Platform team"
  escalation_policy_id = watchfor_escalation_policy.platform.id
}

# 5. The group's channel. Paging reaches one person; the channel tells the
#    team.
resource "watchfor_notification_channel" "slack" {
  name              = "Platform incidents"
  type              = "slack"
  contact_group_ids = [watchfor_contact_group.platform.id]

  slack {
    webhook_url_wo         = var.slack_webhook_url
    webhook_url_wo_version = 1
  }
}

# 6. What is watched, and which group hears about it.
resource "watchfor_http_monitor" "checkout" {
  name                   = "Checkout API"
  target                 = "https://shop.example.com/api/health"
  locations              = data.watchfor_locations.europe.ids
  notification_group_ids = [watchfor_contact_group.platform.id]
}

# Who would be paged right now.
data "watchfor_on_call_schedule" "platform" {
  id = watchfor_on_call_schedule.platform.id
}

output "on_call_now" {
  value = try(data.watchfor_on_call_schedule.platform.on_call.email, null)
}
