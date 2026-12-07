# Every channel except the organization's default one.
list "watchfor_notification_channel" "all" {
  provider = watchfor

  config {
    name_prefix = "shop-"
    is_default  = false
  }
}
