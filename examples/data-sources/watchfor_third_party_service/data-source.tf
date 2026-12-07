# By slug, to see which parts of the service a component can show.
data "watchfor_third_party_service" "github" {
  slug = "github"
}

# By name, when the slug is not known.
data "watchfor_third_party_service" "stripe" {
  name = "Stripe"
}

# The names `third_party.components` of a watchfor_status_page_component
# accepts for GitHub.
output "github_components" {
  value = data.watchfor_third_party_service.github.components
}

output "stripe_slug" {
  value = data.watchfor_third_party_service.stripe.slug
}
