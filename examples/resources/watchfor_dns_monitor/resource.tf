data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The record must exist and resolve to the expected addresses.
resource "watchfor_dns_monitor" "apex" {
  name      = "DNS A record"
  target    = "example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    query_type      = "A"
    resolver        = "1.1.1.1"
    expected_values = ["192.0.2.10", "192.0.2.11"]
    match_mode      = "any_exact"
  }
}
