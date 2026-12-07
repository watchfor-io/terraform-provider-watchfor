# Every Game server monitor whose name starts with "shop-".
list "watchfor_game_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Game server monitor with the tag "production".
list "watchfor_game_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
