# A one-off window for every monitor tagged "database".
resource "watchfor_maintenance_window" "db_upgrade" {
  name             = "Database upgrade"
  description      = "PostgreSQL major version upgrade."
  starts_at        = "2030-03-02T22:00:00Z"
  duration_minutes = 90
  monitor_tags     = ["database"]
}

resource "watchfor_heartbeat_monitor" "billing_export" {
  name = "Billing export"

  settings {
    period_seconds = 3600
  }
}

# Every Sunday at 02:00 local time, for one monitor. The time zone, the
# recurrence and its end are fixed when the window is created: changing one
# of them replaces the window.
resource "watchfor_maintenance_window" "weekly_patching" {
  name             = "Weekly patching"
  starts_at        = "2030-01-06T02:00:00+02:00"
  duration_minutes = 60
  timezone         = "Europe/Vilnius"
  recurrence       = "weekly"
  recurrence_until = "2031-01-05T02:00:00+02:00"
  monitor_ids      = [watchfor_heartbeat_monitor.billing_export.id]
}

# A window a deployment pipeline opens with `apply` and closes with
# `destroy`. on_destroy = "end" ends the window where a delete would also
# drop the record that keeps the deployment out of the uptime figures.
resource "watchfor_maintenance_window" "deploy" {
  name             = "Deployment"
  starts_at        = "2030-06-01T09:00:00Z"
  duration_minutes = 30
  monitor_tags     = ["shop"]
  on_destroy       = "end"
}
