data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# A TCP port that must accept TLS connections.
resource "watchfor_tcp_monitor" "postgres" {
  name      = "Database port"
  target    = "db.example.com:5432"
  locations = data.watchfor_locations.europe.ids

  settings {
    timeout_seconds = 5
  }
}
