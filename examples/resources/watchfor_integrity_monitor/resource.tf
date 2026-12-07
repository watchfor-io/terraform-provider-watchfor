data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# Alert when the visible content, scripts or forms of key pages change.
resource "watchfor_integrity_monitor" "shop" {
  name      = "Shop page integrity"
  target    = "https://shop.example.com"
  interval  = 900
  locations = data.watchfor_locations.europe.ids

  settings {
    pages                 = ["https://shop.example.com/", "https://shop.example.com/checkout"]
    text_change_threshold = 25
    page_thresholds       = { "https://shop.example.com/checkout" = 10 }
    ignore_selectors      = [".cookie-banner"]
    check_script_content  = true
  }
}
