resource "watchfor_status_page" "main" {
  slug = "acme"
  name = "Acme status"
}

resource "watchfor_status_page_component" "website" {
  status_page_id = watchfor_status_page.main.id
  name           = "Website"
  monitor_tags   = ["website"]
}

resource "watchfor_status_page_component" "api" {
  status_page_id = watchfor_status_page.main.id
  name           = "API"
  monitor_tags   = ["api"]
}

resource "watchfor_status_page_component" "github" {
  status_page_id = watchfor_status_page.main.id
  name           = "GitHub"

  third_party {
    service_slug = "github"
  }
}

# Top to bottom. A new component is one more resource and one more line here.
resource "watchfor_status_page_component_order" "main" {
  status_page_id = watchfor_status_page.main.id

  component_ids = [
    watchfor_status_page_component.website.id,
    watchfor_status_page_component.api.id,
    watchfor_status_page_component.github.id,
  ]
}
