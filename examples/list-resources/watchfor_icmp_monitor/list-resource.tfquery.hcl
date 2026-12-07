# Every ICMP (Ping) monitor whose name starts with "shop-".
list "watchfor_icmp_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every ICMP (Ping) monitor with the tag "production".
list "watchfor_icmp_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
