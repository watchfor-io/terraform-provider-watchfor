variable "on_call_emails" {
  type = list(string)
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
    participant_ids = [data.watchfor_member.on_call[0].id]
  }
}

# A release weekend that is known in advance: one person takes every page,
# whatever the rotation says. The times carry their offset; an override is
# usually written in local time.
resource "watchfor_on_call_override" "release_weekend" {
  schedule_id = watchfor_on_call_schedule.primary.id
  member_id   = data.watchfor_member.on_call[1].id
  from        = "2031-03-14T18:00:00+02:00"
  until       = "2031-03-17T08:00:00+02:00"
}
