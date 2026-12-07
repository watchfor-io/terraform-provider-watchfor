# Every SMTP monitor whose name starts with "shop-".
list "watchfor_smtp_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every SMTP monitor with the tag "production".
list "watchfor_smtp_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
