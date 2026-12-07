variable "on_call_emails" {
  type        = list(string)
  description = "Email addresses of the members who take turns, in rotation order."
}

# Participants are members of the organization, looked up by email.
data "watchfor_member" "on_call" {
  count = length(var.on_call_emails)
  email = var.on_call_emails[count.index]
}

locals {
  on_call_ids = data.watchfor_member.on_call[*].id
}

# One week each, handing over on Monday morning.
resource "watchfor_on_call_schedule" "primary" {
  name     = "Primary"
  timezone = "Europe/Vilnius"

  layer {
    rotation        = "weekly"
    handoff_time    = "09:00"
    anchor_date     = "2026-01-05" # a Monday: the first participant starts here
    participant_ids = local.on_call_ids
  }
}

# Two layers. The second one wins where both cover the same time: nights and
# weekends go to a rotation of their own, three days per turn.
resource "watchfor_on_call_schedule" "follow_the_sun" {
  name     = "Platform, with nights"
  timezone = "Europe/Vilnius"

  layer {
    rotation        = "daily"
    handoff_time    = "08:00"
    anchor_date     = "2026-01-05"
    participant_ids = local.on_call_ids
  }

  layer {
    rotation        = "custom"
    interval_days   = 3
    handoff_time    = "18:00"
    anchor_date     = "2026-01-05"
    participant_ids = reverse(local.on_call_ids)

    restrictions {
      start = "18:00"
      end   = "08:00"
    }
  }
}
