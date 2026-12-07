data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

resource "watchfor_http_monitor" "api" {
  name      = "API"
  target    = "https://example.com/api/health"
  locations = data.watchfor_locations.europe.ids
}

# Resume one monitor by ID, on demand:
#
#   terraform apply -invoke=action.watchfor_resume_monitors.api
action "watchfor_resume_monitors" "api" {
  config {
    monitor_ids = [watchfor_http_monitor.api.id]
  }
}
