# Contributing

## Setup

You need Go (the version in `go.mod` or later), Terraform 1.11 or later on `PATH`, and `golangci-lint` 2.x.

```shell
make          # format, lint, unit tests, build
make help     # every target
```

To try a local build with a real configuration, install it and tell Terraform to use it:

```shell
make install
cat > ~/.terraformrc <<EOT
provider_installation {
  dev_overrides {
    "watchfor-io/watchfor" = "$(go env GOPATH)/bin"
  }
  direct {}
}
EOT
```

With a development override there is no `terraform init`; run `terraform plan` directly. OpenTofu reads the same block from `~/.tofurc`.

## Tests

| Command | What it runs | Needs |
| --- | --- | --- |
| `make test` | Unit tests with the race detector | nothing. The test that compares the catalog snapshot with a live API runs only with `WATCHFOR_CATALOG_URL=<API>/meta/monitor-types`; use the API the acceptance tests run against, and `make catalog` with the same variable to refresh the snapshot |
| `make testacc` | Acceptance tests (`internal/provider`) and end-to-end tests (`internal/e2e`) | a test system and the CLI |
| `make sweep` | Deletes objects named `tf-acc-*` that interrupted tests left behind. Only objects older than two hours, so that a sweep never deletes what a run on another CLI is using; `WATCHFOR_SWEEP_MIN_AGE=0 make sweep` deletes all of them | a test system |
| `make validate-examples` | `terraform validate` on every example | nothing |

Acceptance tests create and delete real objects. They **never run against production**: they need `WATCHFOR_API_URL` to point at a test system and refuse the default API.

```shell
export WATCHFOR_API_URL="https://<test system>/api/v1"
export WATCHFOR_API_KEY="<write key of a dedicated test organization>"
export WATCHFOR_API_KEY_READONLY="<read key of the same organization>"   # optional: enables the read-only key test

make testacc                                         # everything
make testacc TESTARGS='-run TestAccAlertRule'        # one group
```

The CLI under test is `terraform` from `PATH`, or the binary named by `TF_ACC_TERRAFORM_PATH`. For OpenTofu:

```shell
export TF_ACC_TERRAFORM_PATH="$(command -v tofu)"
export TF_ACC_PROVIDER_NAMESPACE=hashicorp
export TF_ACC_PROVIDER_HOST=registry.opentofu.org
make testacc
```

A change to a resource is tested on the oldest supported Terraform (1.11), the latest Terraform and the latest OpenTofu; CI does this for pull requests from this repository and every night.

The API allows 60 requests per minute per key. The tests pace themselves; a full run takes about 25 minutes. Use a separate key for each run you start in parallel.

Runs on several CLIs can share one test organization at the same time. Two things make that work: every object has a random name, and tests that change something an organization has only one of are opt-in. The report schedules, of which an organization has two: their test and their example run only with `WATCHFOR_ACC_REPORT_SCHEDULES=1`; set it on one run. The default notification channel and the default contact group: their tests and examples run only with `WATCHFOR_ACC_ORGANIZATION_DEFAULTS=1`, and only when nothing else uses the organization, because every monitor or channel that another test creates meanwhile gets the wrong default (`make testacc TESTARGS='-run "TestAccDefault|TestExamples/resources/watchfor_default_"'`).

On-call tests need people: the test organization must have at least three members (accounts), and its plan must include on-call with room for a few schedules. On-call tests and examples run one at a time for that reason. The test sends real test notifications to throwaway topics on ntfy.sh; the test system and the machine that runs the tests must both be able to reach it.

## Generated files

`make generate` regenerates, offline:

- `internal/monitortype/types_gen.go` — the typed settings of every monitor type, from the catalog snapshot;
- `templates/guides/monitor-types.md` and `templates/guides/monitors-*.md`;
- `docs/` — with tfplugindocs, from the schema descriptions, `templates/` and `examples/`.

Commit the result. CI fails when generated files are stale (`make check-generated`).

`make catalog` refreshes the catalog snapshot from the live API and then regenerates. Do this in its own pull request and read the diff: a new attribute is a feature, a removed or renamed one is a breaking change.

## Changes

- Read [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) first. It has the rules every resource follows and a checklist for adding one.
- One logical change per commit, with a message that says what changed and why.
- Add a line to `CHANGELOG.md` under the unreleased version for anything a user can notice.
- A new attribute needs a description, a test that sets it, and regenerated docs.
- Do not put credentials, hostnames of test systems or personal data into the repository, including test fixtures and commit messages.

## Releases

Maintainers only. A release is a tag `vX.Y.Z` on `main`:

1. Move the unreleased section of `CHANGELOG.md` to the version, with the date.
2. Tag and push the tag. The `Release` workflow builds, signs and publishes; it runs in the protected `release` environment and waits for a reviewer.
3. Never move or delete a published tag. A mistake is fixed by a new patch version.
