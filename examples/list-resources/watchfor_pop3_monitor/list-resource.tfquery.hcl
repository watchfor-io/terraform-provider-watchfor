# Every POP3 monitor whose name starts with "shop-".
list "watchfor_pop3_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every POP3 monitor with the tag "production".
list "watchfor_pop3_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
