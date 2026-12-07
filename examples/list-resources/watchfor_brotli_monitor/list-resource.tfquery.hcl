# Every Brotli monitor whose name starts with "shop-".
list "watchfor_brotli_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Brotli monitor with the tag "production".
list "watchfor_brotli_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
