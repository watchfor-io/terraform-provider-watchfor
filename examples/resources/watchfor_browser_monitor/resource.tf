data "watchfor_locations" "browsers" {
  browser    = true
  capability = "playwright"
}

# Core Web Vitals of the landing page, as a phone sees it.
resource "watchfor_browser_monitor" "landing" {
  name      = "Landing page vitals"
  target    = "https://example.com"
  interval  = 3600
  locations = [data.watchfor_locations.browsers.ids[0]]

  settings {
    preset = "mobile"
  }
}
