# Every IMAP monitor whose name starts with "shop-".
list "watchfor_imap_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every IMAP monitor with the tag "production".
list "watchfor_imap_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
