# Every FTP monitor whose name starts with "shop-".
list "watchfor_ftp_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every FTP monitor with the tag "production".
list "watchfor_ftp_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
