#!/usr/bin/env bash
# Runs `terraform validate` on every example with the provider binary in the
# repository root (make build). No API access and no credentials are needed:
# validation runs the provider's schema and config validation only.
#
# TERRAFORM selects the CLI (default: terraform), so the same script checks
# the examples with OpenTofu: TERRAFORM=tofu ./scripts/validate-examples.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
terraform="${TERRAFORM:-terraform}"

if [[ ! -x "$root/terraform-provider-watchfor" ]]; then
  echo "terraform-provider-watchfor is not built; run 'make build' first" >&2
  exit 1
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cat > "$work/cli.tfrc" <<TFRC
provider_installation {
  dev_overrides {
    "watchfor-io/watchfor" = "$root"
  }
  direct {}
}
TFRC
export TF_CLI_CONFIG_FILE="$work/cli.tfrc" TF_IN_AUTOMATION=1 CHECKPOINT_DISABLE=1

# Actions exist in Terraform 1.14 and later, and not in OpenTofu. An example
# with an action block is skipped where the CLI cannot parse it.
actions=0
version="$("$terraform" version -json 2>/dev/null || true)"
if ! echo "$version" | grep -qi opentofu; then
  minor="$(echo "$version" | sed -n 's/.*"terraform_version": *"1\.\([0-9]*\)\..*/\1/p' | head -1)"
  if [[ -n "$minor" && "$minor" -ge 14 ]]; then
    actions=1
  fi
fi

status=0
count=0
skipped=0
while IFS= read -r dir; do
  rel="${dir#"$root"/}"
  copy="$work/$(echo "$rel" | tr '/' '_')"
  mkdir -p "$copy"
  # An import-by-string-id.tf is an import block with a placeholder ID.
  find "$dir" -maxdepth 1 -name '*.tf' ! -name 'import*' -exec cp {} "$copy/" \;
  if ! grep -qs required_providers "$copy"/*.tf; then
    printf 'terraform {\n  required_providers {\n    watchfor = {\n      source = "watchfor-io/watchfor"\n    }\n  }\n}\n' > "$copy/_versions.tf"
  fi
  if [[ "$actions" -eq 0 ]] && grep -qsE '^action[[:space:]]+"' "$copy"/*.tf; then
    echo "skip  $rel (uses an action; this CLI has none)"
    skipped=$((skipped + 1))
    continue
  fi
  if out="$(cd "$copy" && "$terraform" validate -no-color 2>&1)"; then
    echo "ok    $rel"
  else
    echo "FAIL  $rel"
    echo "$out" | sed 's/^/      /'
    status=1
  fi
  count=$((count + 1))
done < <(find "$root/examples" -name '*.tf' ! -name 'import*' -exec dirname {} \; | sort -u)

echo "$count example directories validated, $skipped skipped, with $("$terraform" version | head -1)"
exit $status
