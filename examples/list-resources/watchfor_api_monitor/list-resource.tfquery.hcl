# Every API monitor whose name starts with "shop-".
list "watchfor_api_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every API monitor with the tag "production".
list "watchfor_api_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
