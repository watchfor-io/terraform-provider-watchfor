data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The sitemap must load, and a sample of its URLs must answer.
resource "watchfor_sitemap_monitor" "site" {
  name      = "Sitemap"
  target    = "https://example.com/sitemap.xml"
  interval  = 1800
  locations = data.watchfor_locations.europe.ids

  settings {
    check_url_count     = 25
    capture_broken_urls = true
  }
}
