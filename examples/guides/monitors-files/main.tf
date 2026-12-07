data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "sftp_private_key" {
  type      = string
  sensitive = true
}

# An SFTP server: log in with a key and list the home directory.
resource "watchfor_sftp_monitor" "sftp" {
  name      = "Partner SFTP"
  target    = "sftp.example.com"
  interval  = 300
  locations = data.watchfor_locations.europe.ids

  settings {
    port                   = 22
    username               = "watchfor"
    private_key_wo         = var.sftp_private_key
    private_key_wo_version = 1
    check_list             = true
  }
}

# An FTPS server that only has to accept connections.
resource "watchfor_ftp_monitor" "ftp" {
  name      = "Legacy FTP"
  target    = "ftp.example.com"
  interval  = 300
  locations = data.watchfor_locations.europe.ids

  settings {
    port   = 21
    secure = true
  }
}
