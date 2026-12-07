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
    participant_ids = data.watchfor_member.on_call[*].id
  }
}

data "watchfor_on_call_schedule" "primary" {
  id = watchfor_on_call_schedule.primary.id
}

# Who is on call right now, and until when. Null when nobody is.
output "on_call_now" {
  value = try("${data.watchfor_on_call_schedule.primary.on_call.email} until ${data.watchfor_on_call_schedule.primary.on_call.until}", "nobody")
}

output "next_shifts" {
  value = [for s in data.watchfor_on_call_schedule.primary.upcoming_shifts : "${s.from}: ${s.email}"]
}
