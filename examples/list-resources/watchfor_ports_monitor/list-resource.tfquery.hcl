# Every Port monitor monitor whose name starts with "shop-".
list "watchfor_ports_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Port monitor monitor with the tag "production".
list "watchfor_ports_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
