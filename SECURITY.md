# Security

## Reporting a vulnerability

Please report a suspected vulnerability privately, not in a public issue.

- Use **Report a vulnerability** on the Security tab of this repository (GitHub private vulnerability reporting), or
- write to hello@watchfor.io with "Terraform provider security" in the subject.

Include the provider version, the Terraform or OpenTofu version, and what is needed to reproduce the problem. Leave real API keys out of the report; if a key was exposed while you investigated, revoke it in the dashboard (Settings → API keys).

A fix for a confirmed vulnerability is released as a new patch version; published versions are never replaced.

## Supported versions

Security fixes are made for the latest released minor version.

## How the provider handles credentials

- The API key is a sensitive provider attribute and is best given in the `WATCHFOR_API_KEY` environment variable. It is sent only to the API named by `base_url`, in the `Authorization` header, over TLS. The provider never disables certificate verification and refuses a `base_url` that is not https (http is accepted for `localhost` only, for development). Redirects are not followed, so the key cannot be carried to another address or downgraded to plain http by one.
- The key is masked in every log line the provider writes, at every log level. Request and response bodies are never logged.
- Credentials of monitors (passwords, tokens, private keys) have write-only attributes (`<name>_wo`) that keep the value out of the plan and the state. The attributes without the suffix are marked sensitive and are stored in the state; protect the state accordingly.
- The provider never reads a credential back from the API. The API returns a mask for stored credentials.
- The provider sends no telemetry and contacts no host other than the API.

## Release integrity

Releases are built by GitHub Actions from a tag. The release job runs in the `release` environment, which holds the signing key and is set up to require a reviewer. Each release has a `SHA256SUMS` file signed with the provider's GPG key (the key registered with the Terraform Registry and the OpenTofu Registry) and a build provenance attestation. The checksum file lists only the provider archives and the registry manifest, as the registries require. Workflow actions are pinned by commit.
