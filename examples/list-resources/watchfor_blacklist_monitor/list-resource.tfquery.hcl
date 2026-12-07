# Every Blacklist (RBL) monitor whose name starts with "shop-".
list "watchfor_blacklist_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Blacklist (RBL) monitor with the tag "production".
list "watchfor_blacklist_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
