data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

resource "watchfor_http_monitor" "website" {
  name      = "Website"
  target    = "https://example.com"
  locations = data.watchfor_locations.europe.ids
}

# Check the monitor as soon as it exists, and again whenever its target
# changes, and fail the apply when the probe cannot reach the site: a smoke
# test of the change.
#
# A terraform_data resource triggers the action, not the monitor itself:
# Terraform 1.17 reports a reference cycle on the next change of a resource
# whose own action_trigger runs an action that refers to it.
resource "terraform_data" "check_website" {
  triggers_replace = [watchfor_http_monitor.website.id, watchfor_http_monitor.website.target]

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.watchfor_check_now.website]
    }
  }
}

action "watchfor_check_now" "website" {
  config {
    monitor_ids     = [watchfor_http_monitor.website.id]
    wait_for_result = true
    timeout_seconds = 120
  }
}

# After a deployment, check every monitor of the shop at once, without
# waiting for the results:
#
#   terraform apply -invoke=action.watchfor_check_now.shop
action "watchfor_check_now" "shop" {
  config {
    tag = "shop"
  }
}
