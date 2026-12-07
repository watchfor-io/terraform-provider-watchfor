resource "watchfor_status_page" "main" {
  slug = "acme"
  name = "Acme status"
}

resource "watchfor_status_page_component" "exports" {
  status_page_id = watchfor_status_page.main.id
  name           = "Exports"
  monitor_tags   = ["exports"]
}

# A known limitation, published by the change that causes it. While this
# resource exists the page shows Exports as degraded. Destroying it closes
# the announcement with the last message and keeps it in the page's history.
resource "watchfor_status_page_announcement" "storage_move" {
  status_page_id         = watchfor_status_page.main.id
  title                  = "Exports are slower while we move storage"
  body                   = "We are moving export storage to new hardware. Until the move is done, an export can take up to an hour."
  initial_status         = "identified"
  severity               = "minor"
  affected_component_ids = [watchfor_status_page_component.exports.id]

  resolve_on_destroy {
    body = "The move is complete. Exports are back to their usual speed."
  }
}
