data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The monitors. Their tags decide which component of the page they are on.
resource "watchfor_http_monitor" "website" {
  name      = "Website"
  target    = "https://example.com"
  locations = data.watchfor_locations.europe.ids
  tags      = ["website"]
}

resource "watchfor_api_monitor" "api" {
  name      = "API health"
  target    = "https://api.example.com/health"
  locations = data.watchfor_locations.europe.ids
  tags      = ["api"]
}

resource "watchfor_ssl_monitor" "api_certificate" {
  name      = "API certificate"
  target    = "api.example.com"
  locations = data.watchfor_locations.europe.ids
  tags      = ["api"]
}

resource "watchfor_heartbeat_monitor" "invoice_run" {
  name = "Nightly invoice run"
  tags = ["billing"]

  settings {
    schedule_mode   = "cron"
    cron_expression = "0 2 * * *"
    timezone        = "Europe/Berlin"
    grace_seconds   = 3600
  }
}

# The page.
resource "watchfor_status_page" "acme" {
  slug        = "acme"
  name        = "Acme status"
  description = "Current state of the Acme website, the API and billing."
}

# One component per thing a customer would name. A component takes every
# monitor that carries one of its tags, so a monitor added later only needs
# the tag.
resource "watchfor_status_page_component" "website" {
  status_page_id = watchfor_status_page.acme.id
  name           = "Website"
  monitor_tags   = ["website"]
}

resource "watchfor_status_page_component" "api" {
  status_page_id = watchfor_status_page.acme.id
  name           = "API"
  description    = "REST API and its certificate"
  monitor_tags   = ["api"]
  display_mode   = "collapsible_group"
  public_cause   = "cause"
}

resource "watchfor_status_page_component" "billing" {
  status_page_id = watchfor_status_page.acme.id
  name           = "Billing"
  monitor_tags   = ["billing"]
}

# A dependency: the parts of GitHub that Acme's deployments need.
data "watchfor_third_party_service" "github" {
  slug = "github"
}

locals {
  github_components = ["Git Operations", "Actions"]
}

resource "watchfor_status_page_component" "github" {
  status_page_id = watchfor_status_page.acme.id
  name           = "GitHub"

  third_party {
    service_slug = data.watchfor_third_party_service.github.slug
    components   = local.github_components
  }

  lifecycle {
    # WatchFor does not check component names: a name GitHub does not have
    # would match nothing. This fails the plan instead. When the names
    # could not be read, the list is empty and the check is skipped.
    precondition {
      condition = (
        length(data.watchfor_third_party_service.github.components) == 0 ||
        length(setsubtract(local.github_components, data.watchfor_third_party_service.github.components)) == 0
      )
      error_message = "GitHub's status page does not list all of: ${join(", ", local.github_components)}."
    }
  }
}

# The order on the page, top to bottom.
resource "watchfor_status_page_component_order" "acme" {
  status_page_id = watchfor_status_page.acme.id

  component_ids = [
    watchfor_status_page_component.website.id,
    watchfor_status_page_component.api.id,
    watchfor_status_page_component.billing.id,
    watchfor_status_page_component.github.id,
  ]
}

output "status_page_url" {
  value = watchfor_status_page.acme.url
}
