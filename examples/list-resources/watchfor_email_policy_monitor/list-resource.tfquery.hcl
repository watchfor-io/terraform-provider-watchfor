# Every Email Security monitor whose name starts with "shop-".
list "watchfor_email_policy_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Email Security monitor with the tag "production".
list "watchfor_email_policy_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
