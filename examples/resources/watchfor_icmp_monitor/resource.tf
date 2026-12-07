data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Ping, with packet loss and latency.
resource "watchfor_icmp_monitor" "gateway" {
  name      = "Edge gateway"
  target    = "gateway.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    count = 5
  }
}
