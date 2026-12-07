# A nightly job that must report in. `ping_url` is the URL the job calls.
resource "watchfor_heartbeat_monitor" "backup" {
  name = "Nightly backup"

  settings {
    schedule_mode   = "cron"
    cron_expression = "0 3 * * *"
    timezone        = "Europe/Berlin"
    grace_seconds   = 1800
  }
}

output "backup_ping_url" {
  value     = watchfor_heartbeat_monitor.backup.ping_url
  sensitive = true
}
