data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The CMS the site runs, and its version.
resource "watchfor_cms_monitor" "blog" {
  name      = "Blog CMS"
  target    = "https://blog.example.com"
  interval  = 1800
  locations = data.watchfor_locations.europe.ids

  settings {
    expected_cms = "wordpress"
  }
}
