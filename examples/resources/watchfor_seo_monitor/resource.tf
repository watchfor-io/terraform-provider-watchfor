data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# What search engines see on key pages: indexable, canonical, status.
resource "watchfor_seo_monitor" "pages" {
  name      = "SEO of key pages"
  target    = "https://example.com"
  interval  = 3600
  locations = data.watchfor_locations.europe.ids

  settings {
    pages = ["https://example.com/", "https://example.com/pricing"]
    track = ["title", "canonical", "robots", "status"]
    defaults = {
      indexable = true
      canonical = "self"
      status    = 200
    }
    expect = {
      "https://example.com/pricing" = { indexable = true }
    }
    check_sitemap = true
  }
}
