# Every SFTP monitor whose name starts with "shop-".
list "watchfor_sftp_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every SFTP monitor with the tag "production".
list "watchfor_sftp_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
