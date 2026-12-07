# A status page with everything the status page resources can express: a
# password, every optional setting, components by monitor ID, by tag and for
# an external service, their order, and announcements. The end-to-end test
# applies this, expects an empty plan, then imports every object with a
# generated configuration and expects an empty plan again.

variable "prefix" {
  type        = string
  description = "Starts the slug of the page and the name of the monitor, so that leftovers can be swept."
}

variable "secret" {
  type        = string
  sensitive   = true
  default     = "tf-acc-not-a-real-secret"
  description = "Stands in for the password of the page."
}

# A heartbeat monitor: it exists and can be put on a component, and no check
# ever runs.
resource "watchfor_heartbeat_monitor" "job" {
  name = "${var.prefix}job"
  tags = ["tfacc:e2e"]

  settings {
    period_seconds = 3600
  }
}

resource "watchfor_status_page" "page" {
  slug                   = "${var.prefix}page"
  name                   = "End-to-end status page"
  description            = "Every setting of a status page."
  public                 = false
  auto_publish_incidents = false
  dim_untracked_days     = false
  theme                  = "dark"
  logo_position          = "center"
  password_wo            = var.secret
  password_wo_version    = 1
}

resource "watchfor_status_page_component" "by_id" {
  status_page_id = watchfor_status_page.page.id
  name           = "By ID"
  description    = "One monitor, chosen by its ID."
  display_mode   = "expanded"
  public_cause   = "full"
  game_details   = "live"
  monitor_ids    = [watchfor_heartbeat_monitor.job.id]
}

resource "watchfor_status_page_component" "by_tag" {
  status_page_id = watchfor_status_page.page.id
  name           = "By tag"
  display_mode   = "collapsible_group"
  public_cause   = "cause"
  monitor_tags   = ["tfacc:e2e", "tfacc:none"]
}

resource "watchfor_status_page_component" "both" {
  status_page_id = watchfor_status_page.page.id
  name           = "By ID and by tag"
  monitor_ids    = [watchfor_heartbeat_monitor.job.id]
  monitor_tags   = ["tfacc:e2e"]
}

resource "watchfor_status_page_component" "service_parts" {
  status_page_id = watchfor_status_page.page.id
  name           = "Parts of a service"

  third_party {
    service_slug = "github"
    components   = ["Git Operations", "API Requests"]
  }
}

resource "watchfor_status_page_component" "service" {
  status_page_id = watchfor_status_page.page.id
  name           = "A whole service"

  third_party {
    service_slug = "cloudflare"
  }
}

resource "watchfor_status_page_component" "empty" {
  status_page_id = watchfor_status_page.page.id
  name           = "Nothing behind it yet"
}

resource "watchfor_status_page_component_order" "order" {
  status_page_id = watchfor_status_page.page.id

  component_ids = [
    watchfor_status_page_component.service_parts.id,
    watchfor_status_page_component.by_tag.id,
    watchfor_status_page_component.empty.id,
    watchfor_status_page_component.by_id.id,
    watchfor_status_page_component.service.id,
    watchfor_status_page_component.both.id,
  ]
}

resource "watchfor_status_page_announcement" "scoped" {
  status_page_id         = watchfor_status_page.page.id
  title                  = "Scoped to components and a monitor"
  body                   = "The job runs on reduced capacity."
  initial_status         = "monitoring"
  severity               = "major"
  affected_component_ids = [watchfor_status_page_component.by_id.id, watchfor_status_page_component.by_tag.id]
  affected_monitor_ids   = [watchfor_heartbeat_monitor.job.id]

  resolve_on_destroy {
    body = "Capacity is back."
  }
}

resource "watchfor_status_page_announcement" "plain" {
  status_page_id = watchfor_status_page.page.id
  title          = "About the whole page"
  body           = "Left to the defaults."
}

# Address → import ID of everything the test imports.
output "import_ids" {
  value = {
    "watchfor_status_page.page"                    = watchfor_status_page.page.id
    "watchfor_status_page_component.by_id"         = "${watchfor_status_page.page.id}/${watchfor_status_page_component.by_id.id}"
    "watchfor_status_page_component.by_tag"        = "${watchfor_status_page.page.id}/${watchfor_status_page_component.by_tag.id}"
    "watchfor_status_page_component.both"          = "${watchfor_status_page.page.id}/${watchfor_status_page_component.both.id}"
    "watchfor_status_page_component.service_parts" = "${watchfor_status_page.page.id}/${watchfor_status_page_component.service_parts.id}"
    "watchfor_status_page_component.service"       = "${watchfor_status_page.page.id}/${watchfor_status_page_component.service.id}"
    "watchfor_status_page_component.empty"         = "${watchfor_status_page.page.id}/${watchfor_status_page_component.empty.id}"
    "watchfor_status_page_component_order.order"   = watchfor_status_page_component_order.order.id
    "watchfor_status_page_announcement.scoped"     = "${watchfor_status_page.page.id}/${watchfor_status_page_announcement.scoped.id}"
    "watchfor_status_page_announcement.plain"      = "${watchfor_status_page.page.id}/${watchfor_status_page_announcement.plain.id}"
  }
}
