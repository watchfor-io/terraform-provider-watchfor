# Every UDP monitor whose name starts with "shop-".
list "watchfor_udp_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every UDP monitor with the tag "production".
list "watchfor_udp_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
