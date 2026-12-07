# Every Sitemap monitor whose name starts with "shop-".
list "watchfor_sitemap_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every Sitemap monitor with the tag "production".
list "watchfor_sitemap_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
