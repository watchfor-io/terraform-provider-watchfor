# Every NTP monitor whose name starts with "shop-".
list "watchfor_ntp_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every NTP monitor with the tag "production".
list "watchfor_ntp_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
