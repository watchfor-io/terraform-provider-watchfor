# A variable is imported by its name. The value of a secret cannot be read:
# after the import the first apply sends it again.
terraform import watchfor_variable.staging_url STAGING_URL
