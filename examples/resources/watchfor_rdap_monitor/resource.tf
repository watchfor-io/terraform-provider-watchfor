data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Domain registration: expiry, registrar and status changes.
resource "watchfor_rdap_monitor" "domain" {
  name      = "example.com registration"
  target    = "example.com"
  interval  = 86400
  locations = data.watchfor_locations.europe.ids

  settings {
    expiry_reminder_days = [30, 14, 7]
  }
}
