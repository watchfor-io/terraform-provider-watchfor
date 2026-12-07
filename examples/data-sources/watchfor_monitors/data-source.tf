# The monitors of the shop, whoever manages them.
data "watchfor_monitors" "shop" {
  tag = "shop"
}

# Warn when one of them is paused.
check "shop_monitors_run" {
  assert {
    condition     = alltrue([for m in data.watchfor_monitors.shop.monitors : !m.paused])
    error_message = "A monitor of the shop is paused: ${join(", ", [for m in data.watchfor_monitors.shop.monitors : m.name if m.paused])}."
  }
}

# Every HTTP monitor, by name.
data "watchfor_monitors" "http" {
  type = "http"
}

output "http_monitors" {
  value = { for m in data.watchfor_monitors.http.monitors : m.name => m.target }
}
