data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Whether the site serves Brotli-compressed responses.
resource "watchfor_brotli_monitor" "site" {
  name      = "Compression"
  target    = "https://example.com"
  interval  = 1800
  locations = data.watchfor_locations.europe.ids

  settings {
    timeout_seconds = 15
  }
}
