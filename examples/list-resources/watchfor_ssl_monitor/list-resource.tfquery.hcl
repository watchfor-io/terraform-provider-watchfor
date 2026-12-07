# Every SSL / TLS monitor whose name starts with "shop-".
list "watchfor_ssl_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every SSL / TLS monitor with the tag "production".
list "watchfor_ssl_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
