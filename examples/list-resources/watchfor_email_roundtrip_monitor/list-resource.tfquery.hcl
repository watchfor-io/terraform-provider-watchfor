# Every Email round-trip monitor whose name starts with "shop-".
list "watchfor_email_roundtrip_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Email round-trip monitor with the tag "production".
list "watchfor_email_roundtrip_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
