# Every Page integrity monitor whose name starts with "shop-".
list "watchfor_integrity_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Page integrity monitor with the tag "production".
list "watchfor_integrity_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
