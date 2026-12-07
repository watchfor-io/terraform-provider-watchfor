# Every Favicon monitor whose name starts with "shop-".
list "watchfor_favicon_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Favicon monitor with the tag "production".
list "watchfor_favicon_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
