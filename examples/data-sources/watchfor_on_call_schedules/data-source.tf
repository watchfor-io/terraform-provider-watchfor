data "watchfor_on_call_schedules" "all" {}

# Every schedule with the person who is on call on it right now.
output "on_call_by_schedule" {
  value = { for s in data.watchfor_on_call_schedules.all.schedules : s.name => s.on_call_email }
}
