# Every contact group except the organization's default one, which cannot
# be deleted and is usually left out of a configuration.
list "watchfor_contact_group" "all" {
  provider = watchfor

  config {
    name_prefix = "shop-"
    is_default  = false
  }
}
