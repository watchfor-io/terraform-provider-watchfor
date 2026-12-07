# Every TCP monitor whose name starts with "shop-".
list "watchfor_tcp_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every TCP monitor with the tag "production".
list "watchfor_tcp_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
