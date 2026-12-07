# Every SEO monitor monitor whose name starts with "shop-".
list "watchfor_seo_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every SEO monitor monitor with the tag "production".
list "watchfor_seo_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
