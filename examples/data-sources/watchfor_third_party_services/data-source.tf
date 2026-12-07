# Every service a status page component can mirror.
data "watchfor_third_party_services" "all" {}

# Only payment providers.
data "watchfor_third_party_services" "payments" {
  category = "Payments"
}

output "third_party_services" {
  value = { for s in data.watchfor_third_party_services.all.services : s.slug => s.name }
}

output "payment_service_slugs" {
  value = data.watchfor_third_party_services.payments.slugs
}
