data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Whether the site serves its favicon. The type has only the settings every
# monitor has.
resource "watchfor_favicon_monitor" "site" {
  name      = "Favicon"
  target    = "https://example.com"
  interval  = 1800
  locations = data.watchfor_locations.europe.ids
}
