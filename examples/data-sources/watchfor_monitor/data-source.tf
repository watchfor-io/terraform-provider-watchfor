data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

resource "watchfor_http_monitor" "website" {
  name      = "Website"
  target    = "https://example.com"
  locations = data.watchfor_locations.europe.ids
}

# The monitor as the server has it: status, last check, and every setting
# with the server's defaults filled in.
data "watchfor_monitor" "website" {
  id = watchfor_http_monitor.website.id
}

# A setting the configuration left to the server.
output "website_timeout_seconds" {
  value = jsondecode(data.watchfor_monitor.website.config_json).timeoutSeconds
}

# A monitor that is managed somewhere else is looked up by its exact name:
#
#   data "watchfor_monitor" "legacy_shop" {
#     name = "Legacy shop"
#   }
#
# and referenced, for example, as the monitor of an alert rule:
#
#   monitor_id = data.watchfor_monitor.legacy_shop.id
