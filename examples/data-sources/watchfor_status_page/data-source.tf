resource "watchfor_status_page" "main" {
  slug = "acme"
  name = "Acme status"
}

# By slug: the way to find a page that the dashboard or another
# configuration manages, for example to add components to it.
data "watchfor_status_page" "by_slug" {
  slug = watchfor_status_page.main.slug
}

# By ID.
data "watchfor_status_page" "by_id" {
  id = watchfor_status_page.main.id
}

output "status_page_address" {
  value = data.watchfor_status_page.by_slug.url
}

output "component_names" {
  value = [for c in data.watchfor_status_page.by_slug.components : c.name]
}
