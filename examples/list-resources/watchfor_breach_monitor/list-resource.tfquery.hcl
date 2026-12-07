# Every Breach monitor whose name starts with "shop-".
list "watchfor_breach_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Breach monitor with the tag "production".
list "watchfor_breach_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
