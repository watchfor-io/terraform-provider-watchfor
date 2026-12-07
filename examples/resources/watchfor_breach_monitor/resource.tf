data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Addresses of the domain in known data breaches. The type has no settings.
resource "watchfor_breach_monitor" "domain" {
  name      = "Breaches of example.com"
  target    = "example.com"
  interval  = 21600
  locations = data.watchfor_locations.europe.ids
}
