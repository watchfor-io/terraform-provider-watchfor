data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Which CDN serves the site, and how often it answers from its cache.
resource "watchfor_cdn_monitor" "site" {
  name      = "CDN"
  target    = "https://example.com"
  interval  = 600
  locations = data.watchfor_locations.europe.ids

  settings {
    expected_provider = "cloudflare"
    track_cache       = true
  }
}
