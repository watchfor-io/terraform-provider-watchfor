resource "watchfor_status_page" "main" {
  slug = "acme"
  name = "Acme status"
}

# Monitors by tag: every monitor tagged `api`, also the ones tagged later.
resource "watchfor_status_page_component" "api" {
  status_page_id = watchfor_status_page.main.id
  name           = "API"
  description    = "REST API and webhooks"
  monitor_tags   = ["api"]
  display_mode   = "collapsible_group"
}

# One monitor by ID.
resource "watchfor_heartbeat_monitor" "backup" {
  name = "Nightly backup"

  settings {
    schedule_mode  = "period"
    period_seconds = 86400
    grace_seconds  = 3600
  }
}

resource "watchfor_status_page_component" "backups" {
  status_page_id = watchfor_status_page.main.id
  name           = "Backups"
  monitor_ids    = [watchfor_heartbeat_monitor.backup.id]
}

# A service you depend on: two parts of GitHub's own status page.
resource "watchfor_status_page_component" "github" {
  status_page_id = watchfor_status_page.main.id
  name           = "GitHub"

  third_party {
    service_slug = "github"
    components   = ["Git Operations", "API Requests"]
  }
}
