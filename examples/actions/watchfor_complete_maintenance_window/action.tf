variable "deploy_started_at" {
  type        = string
  description = "When the deployment starts (RFC 3339), set by the pipeline."
  default     = "2030-06-01T09:00:00Z"
}

resource "watchfor_maintenance_window" "deploy" {
  name             = "Deployment"
  starts_at        = var.deploy_started_at
  duration_minutes = 60
  monitor_tags     = ["shop"]
}

# The deployment usually takes ten minutes, not the sixty the window is
# planned for. When it is done, the pipeline ends the window, so that alerts
# resume and the rest of the hour counts towards uptime again:
#
#   terraform apply -invoke=action.watchfor_complete_maintenance_window.deploy
#
# A window that is not running (not started yet, or already over) is left as
# it is, with a warning.
action "watchfor_complete_maintenance_window" "deploy" {
  config {
    maintenance_window_id = watchfor_maintenance_window.deploy.id
  }
}
