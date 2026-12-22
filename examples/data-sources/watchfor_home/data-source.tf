data "watchfor_home" "cabin" {
  name = "Cabin"
}

# The keys of the checks in the safety row, for check_override blocks of
# watchfor_home_alerting.
output "safety_checks" {
  value = [for c in data.watchfor_home.cabin.checks : c.key if c.group == "safety"]
}

# A new router goes in: no alerts from the home meanwhile.
resource "watchfor_maintenance_window" "new_router" {
  name             = "New router in the cabin"
  starts_at        = "2030-03-02T09:00:00Z"
  duration_minutes = 60
  monitor_ids      = [data.watchfor_home.cabin.monitor_id]
}
