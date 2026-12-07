# Every MTR (Traceroute) monitor whose name starts with "shop-".
list "watchfor_mtr_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every MTR (Traceroute) monitor with the tag "production".
list "watchfor_mtr_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
