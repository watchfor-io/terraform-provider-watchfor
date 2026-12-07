# Every CDN monitor whose name starts with "shop-".
list "watchfor_cdn_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every CDN monitor with the tag "production".
list "watchfor_cdn_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
