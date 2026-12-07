# Monitoring locations in Europe, for the `locations` of a monitor.
data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Locations that can reach IPv6 targets.
data "watchfor_locations" "ipv6" {
  browser    = false
  capability = "ipv6"
}

# Browser locations, for `browser`, `playwright` and browser-mode
# `integrity` monitors.
data "watchfor_locations" "browsers" {
  browser = true
}

output "european_location_names" {
  value = [for l in data.watchfor_locations.europe.locations : l.name]
}
