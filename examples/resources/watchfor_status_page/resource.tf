# A public status page. Its address ends with the slug.
resource "watchfor_status_page" "main" {
  slug        = "acme"
  name        = "Acme status"
  description = "Current state of the Acme API, the website and the services they depend on."
}

# A page for partners, behind a password. The password is write-only: it is
# sent to WatchFor and never stored in the plan or the state.
variable "partner_status_page_password" {
  type      = string
  sensitive = true
}

resource "watchfor_status_page" "partners" {
  slug                = "acme-partners"
  name                = "Acme partner status"
  theme               = "dark"
  password_wo         = var.partner_status_page_password
  password_wo_version = 1
}

output "status_page_url" {
  value = watchfor_status_page.main.url
}
