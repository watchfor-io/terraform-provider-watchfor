# Every Core Web Vitals monitor whose name starts with "shop-".
list "watchfor_browser_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Core Web Vitals monitor with the tag "production".
list "watchfor_browser_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
