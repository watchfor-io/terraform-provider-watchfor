# Every Heartbeat / Cron monitor whose name starts with "shop-".
list "watchfor_heartbeat_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Heartbeat / Cron monitor with the tag "production".
list "watchfor_heartbeat_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
