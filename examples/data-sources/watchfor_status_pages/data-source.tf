data "watchfor_status_pages" "all" {}

locals {
  # Slug → public address of every status page of the organization.
  status_page_urls = { for p in data.watchfor_status_pages.all.status_pages : p.slug => p.url }

  # Pages that visitors can open without a password.
  open_pages = [for p in data.watchfor_status_pages.all.status_pages : p.slug if p.public && !p.password_protected]
}
