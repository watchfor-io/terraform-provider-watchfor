# Every Browser check monitor whose name starts with "shop-".
list "watchfor_playwright_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Browser check monitor with the tag "production".
list "watchfor_playwright_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
