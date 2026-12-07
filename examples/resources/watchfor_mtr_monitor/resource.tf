data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The route to the host, hop by hop.
resource "watchfor_mtr_monitor" "route" {
  name      = "Route to the data centre"
  target    = "example.com"
  interval  = 300
  locations = data.watchfor_locations.europe.ids

  settings {
    protocol = "icmp"
    count    = 5
    max_hops = 30
  }
}
