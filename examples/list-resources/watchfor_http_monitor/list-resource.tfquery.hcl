# Every HTTP / HTTPS monitor whose name starts with "shop-".
list "watchfor_http_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every HTTP / HTTPS monitor with the tag "production".
list "watchfor_http_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
