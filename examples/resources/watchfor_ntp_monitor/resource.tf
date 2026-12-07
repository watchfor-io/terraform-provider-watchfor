data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# A time server must answer and be close to the right time.
resource "watchfor_ntp_monitor" "time" {
  name      = "Time server"
  target    = "ntp.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    max_abs_offset_ms = 500
    require_synced    = true
  }
}
