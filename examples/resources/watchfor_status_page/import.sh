# A status page is imported by its ID (a UUID), not by its slug. The ID is in
# the address of the page's editor in the dashboard and in GET /status-pages;
# the watchfor_status_page data source finds it by slug.
terraform import watchfor_status_page.main 5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35
