# A job that runs every 15 minutes. WatchFor alerts when no ping arrives
# within the period plus the grace time.
resource "watchfor_heartbeat_monitor" "queue_worker" {
  name = "Queue worker"
  tags = ["jobs"]

  settings {
    schedule_mode  = "period"
    period_seconds = 900
    grace_seconds  = 300
  }
}

# A cron job, in the time zone its schedule is written in.
resource "watchfor_heartbeat_monitor" "invoice_export" {
  name = "Invoice export"
  tags = ["jobs", "finance"]

  settings {
    schedule_mode   = "cron"
    cron_expression = "30 2 * * 1-5"
    timezone        = "Europe/Berlin"
    grace_seconds   = 3600
  }
}

# A warning when the job reports that it took longer than ten minutes.
resource "watchfor_alert_rule" "export_slow" {
  monitor_id = watchfor_heartbeat_monitor.invoice_export.id
  name       = "Invoice export is slow"
  metric     = "heartbeat.duration_ms"
  operator   = ">"
  value      = "600000"
  severity   = "warning"
}

# The URLs the jobs call when they finish: curl -fsS "$PING_URL"
output "ping_urls" {
  sensitive = true
  value = {
    queue_worker   = watchfor_heartbeat_monitor.queue_worker.ping_url
    invoice_export = watchfor_heartbeat_monitor.invoice_export.ping_url
  }
}
