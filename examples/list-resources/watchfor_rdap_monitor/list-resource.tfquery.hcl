# Every Domain (RDAP) monitor whose name starts with "shop-".
list "watchfor_rdap_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Domain (RDAP) monitor with the tag "production".
list "watchfor_rdap_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
