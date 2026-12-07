# Every CMS monitor whose name starts with "shop-".
list "watchfor_cms_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every CMS monitor with the tag "production".
list "watchfor_cms_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
