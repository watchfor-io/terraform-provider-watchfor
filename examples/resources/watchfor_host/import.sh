# A host is imported by its ID: the `id` field of GET /hosts, or an element
# of `ids` of the watchfor_hosts data source. The token of an imported host
# is not known to Terraform until it is rotated.
terraform import watchfor_host.db1 7d6c5b4a-3f2e-4d1c-8b0a-9f8e7d6c5b4a
