data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# What applies to all the monitor's rules belongs on the monitor: the
# default rules are created that way, and no rule resource is needed.
resource "watchfor_http_monitor" "shop" {
  name                   = "Shop"
  target                 = "https://shop.example.com"
  locations              = data.watchfor_locations.europe.ids
  confirmation_threshold = 2 # every rule waits for two failed checks

  settings {
    accepted_status_codes = ["2xx", "3xx", "401"] # the default status rule accepts 401
  }
}

# A rule of your own: a warning when the shop answers slowly for 5 minutes.
resource "watchfor_alert_rule" "slow" {
  monitor_id      = watchfor_http_monitor.shop.id
  name            = "Shop is slow"
  metric          = "response_time"
  operator        = ">"
  value           = "1500"
  severity        = "warning"
  duration_window = 300
}

# The monitor's default "Availability Check" rule, taken over for what the
# monitor cannot say: its own name and a warning instead of a critical
# incident. Without adopt_system_rule the API would refuse a second rule for
# the same metric.
resource "watchfor_alert_rule" "down" {
  monitor_id        = watchfor_http_monitor.shop.id
  adopt_system_rule = true
  name              = "Shop is down"
  metric            = "success"
  operator          = "=="
  value             = "false"
  severity          = "warning"
}
