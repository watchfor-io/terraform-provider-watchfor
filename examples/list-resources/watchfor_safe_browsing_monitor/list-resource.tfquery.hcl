# Every Safe Browsing monitor whose name starts with "shop-".
list "watchfor_safe_browsing_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Safe Browsing monitor with the tag "production".
list "watchfor_safe_browsing_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
