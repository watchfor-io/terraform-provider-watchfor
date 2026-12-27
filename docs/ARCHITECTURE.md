# Architecture

For maintainers. This is how the provider is built and how to add to it. The Terraform Registry does not publish this file; it only reads `index.md` and the `resources/`, `data-sources/` and `guides/` directories next to it.

Read sections 1–3 before changing anything. Section 8 is the checklist for a new resource or data source, with a skeleton to copy.

## 1. Layout

```
main.go                         provider server, registry address
internal/client/                HTTP client: auth, rate limit, retries, pagination, errors, bulk reads
internal/catalog/               snapshot of GET /meta/monitor-types?include=schema (go generate)
internal/settings/              the settings engine: a table of fields → a block, and block ↔ API config
internal/monitortype/           the table for every monitor type, generated from the catalog
internal/secret/                the one helper for credentials (sensitive + write-only + version)
internal/tz/                    the names of the IANA time zones, generated from the Go toolchain's tz database
internal/provider/              provider, resources, data sources, actions, list resources, identity, and their tests
internal/acctest/               shared by acceptance tests: provider factory, pre-check, names, API client
internal/e2e/                   tests with a built binary and the real CLI: examples, all monitor and channel
                                types with import, request count of a refresh
internal/docsgen/               writes the generated guides into templates/guides/
examples/                       every example in the documentation; all of them are applied in CI
templates/                      tfplugindocs templates and guides (some generated, some written by hand)
docs/                           generated documentation (committed), and this file
tools/                          own Go module: pins tfplugindocs
```

## 2. The contract

These rules are what makes the provider predictable. Every resource follows them; the tests enforce them.

1. **The plan after an apply is empty.** Also after an import with generated configuration. Every acceptance step checks it (terraform-plugin-testing fails a step whose follow-up plan is not empty), and `internal/e2e` checks it for every example and every monitor type.
2. **State holds what the configuration says, not what the API echoes.** After a create or update, attributes the configuration set go to state from the plan. Only values the configuration left to the server are taken from the response.
3. **If the API stored something else than the configuration says, that is an error, not a diff.** The provider compares what it sent with what came back (`…Mismatches` functions). A difference fails the apply with a message that names the stored form. For a create the object is removed again, so nothing half-right stays behind. Silent acceptance would mean a difference on every later plan.
4. **No static defaults for API fields.** A field the server defaults is `Optional + Computed` without `Default`. A default in the schema that later differs from the API's is a breaking change. (`adopt_system_rule` has a default: it is provider behaviour, not an API field.)
5. **Optional settings follow subset semantics** where the server fills in defaults the user did not ask for (monitor settings, the monitor's alerting numbers): an attribute that is not set stays null in state and is not tracked; one that is set is refreshed; removing it sends `null`, which resets it on the server. Import reads every setting that differs from the server's default (`Field.Default`, from the catalog) and leaves empty lists out: generated configuration lists what was changed, and a hand-written configuration that leaves the defaults out plans empty after an import (`TestAccMonitor_importIntoHandWrittenConfig`).
6. **Credentials are never read back.** The API masks them. See section 5.
7. **Decoding is tolerant.** Unknown JSON fields are ignored; a value of an unexpected type becomes null. An API release must not break a refresh.
8. **`UseStateForUnknown` only for values that cannot change by themselves**: IDs, creation timestamps, and server-chosen values that stay as they are until someone changes them. A value another resource can change in the same apply (an alert rule's `failure_threshold`, which the monitor can overwrite) is still planned from state, and the write then stores the planned value, not the response: the next refresh picks the change up without an "inconsistent result" error.
9. **Every resource can be imported**, with one ID format: a single ID, or parts joined by `/` for a child (`<monitor_id>/<rule_id>`). Every resource also has an identity made of the same parts and the organization (section 13), and can be imported by it.
10. **Nothing secret is logged.** The client masks the API key in every log line and never logs request or response bodies.

## 3. Anatomy of a resource

`internal/provider/alert_rule_resource.go` is the reference for a resource with flat attributes. `monitor_*.go` is the same structure spread over four files because of its size. One resource is one file, plus `<name>_resource_test.go`.

A resource has:

| Part | What it does |
| --- | --- |
| `<name>Model` struct | The state, with `tfsdk` tags. Framework types only (`types.String`, `types.Set`, …). |
| `Schema` | Attributes with `MarkdownDescription`, validators, plan modifiers. Descriptions are the documentation. |
| `Configure` | `r.client = resourceClient(req, resp)`. |
| `Create` / `Read` / `Update` / `Delete` | Thin: read plan/state, build the request, call the client, map the response, set state. |
| `ImportState` | Validates the ID format and sets the ID attributes. |
| `<name>FromAPI(prior, api, importing)` | API object → model. `prior` supplies what the API cannot know (which optional attributes are tracked, the user's spelling of an equivalent value). Used by Read, and by the two functions below. |
| `<name>Applied(plan, api)` | State after a write: the plan, with unknown (server-chosen) values filled from the response. |
| `<name>Mismatches(plan, api)` | Where the API stored something else than the plan asked for. Non-empty → error (rule 3). |
| `<name>Changes(want, have)` | The PATCH body: only what differs. Uses `client.Nullable` for "omit", "null" and "value". |
| `ModifyPlan` (only if needed) | Cross-attribute plan logic an attribute plan modifier cannot do. |
| `ValidateConfig` (only if needed) | Cross-attribute validation without the API. Must skip unknown values. |

Flow of a write:

```
plan ──► request body ──► client ──► response
                                        │
            mismatches(plan, response) ─┤ non-empty: error (create: delete the object again)
                                        ▼
                              state = applied(plan, response)
```

Flow of a read:

```
state.id ──► client.Get ──► 404: resp.State.RemoveResource (the next plan recreates)
                         └► state = fromAPI(prior state, response, importing = state.Name.IsNull())
```

"Importing" is detected by a required attribute being null: after `terraform import` only the ID is in state.

## 4. The client (`internal/client`)

Resources never build HTTP requests. They call typed methods; add yours next to the existing ones, one file per API object (`monitors.go`, `alert_rules.go`, `locations.go`).

```go
// GetThing reads one thing.
func (c *Client) GetThing(ctx context.Context, id string) (*Thing, error) {
	var out Thing
	if err := c.do(ctx, request{method: http.MethodGet, path: "/things/" + url.PathEscape(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}
```

What `do` already handles, so a method must not:

- **Authentication, User-Agent, organization header.**
- **Rate limiting.** A token bucket per API key, shared by every client of that key in the process, sized from the limit the API reports in `X-RateLimit-Limit`. A response with no requests remaining pauses the client until the window passes.
- **Retries.** `429`: waits for `Retry-After` and repeats, any method (the request was not processed). A second `429` in a row at least doubles the wait, whatever the hint says, for up to 150 s per call: the API's hint has been a second while a full window had no free slot, and the first request of a command (`GET /me`) must outlast that. `409` with `Retry-After` (another change of the organization holds the lock, nothing was written): waits and repeats, any method. `Client.withoutRetries()` is for the one request that must be sent exactly once. `5xx` and transport errors: repeats GET, PUT, PATCH and DELETE, and POST only when the request has an idempotency key.
- **Errors.** Non-2xx → `*client.APIError` with status, the API's `code` and `message`, method and path. Helpers: `client.IsNotFound`, `IsConflict`, `IsForbidden`.
- **Read-only keys.** After `GET /me` said the key has the `read` scope, a write fails locally with `*client.ReadOnlyKeyError`.
- **Logging** through `tflog`, with the key masked. Never log a body.

Rules for new methods:

- **Create** takes an `idempotencyKey` parameter. The resource generates it once per create (`client.NewIdempotencyKey()`), so a retry after a lost response replays the first result.
- **Delete** treats 404 as success.
- **PATCH bodies** use `client.Nullable[T]` with the `omitzero` JSON option: zero value = omit, `client.Null[T]()` = JSON null, `client.Value(v)` = value.
- **Lists**: `listAll` for cursor-paginated endpoints, `listUnpaged` for endpoints that return everything and refuse `limit`.
- **Response structs** contain only what the provider uses. Keep volatile fields (status, last check) out.
- **Timestamps** stay strings in the client struct, so state holds exactly what the API wrote.
- **Bulk reads** (`bulk.go`, "Bulk reads: by ID or the listing" below): where the API supports `GET /monitors?include=config,alert_rules`, the client answers `GetMonitor`, `GetAlertRule` and `ListAlertRules` from batched requests: by ID (`?ids=…`, up to 100; reads that wait at the same time share one request) or from the paged listing of every monitor of the organization. Which one is `Config.BulkRead`: `BulkAuto` (the provider's default), `BulkOrganization`, `BulkByID`. Every method that writes to a monitor or one of its rules starts with `defer c.bulk.writing(monitorID)()`: it drops the monitor from the cache before the request and again after it returns, so that a bulk answer that arrived while the write was on its way is not used afterwards (`TestBulkReadDuringAWrite`); `CreateMonitor` also calls `c.bulk.createdMonitor`. A new child object of a monitor that should be bulk-read needs the same treatment; anything else needs nothing. Code that reads many known monitors one at a time (a list resource) calls `PrefetchMonitors` with their IDs first: 100 per request instead of one each. An older API answers 400 to the first attempt and the client falls back to single GETs for the rest of the process. Data sources that report status (`GetMonitorStatus`) never use the cache.

Unit tests for the client use `httptest` (`client_test.go`, `bulk_test.go`): every retry rule, the limiter, pagination and the cache are tested there, not in acceptance tests.

### Bulk reads: by ID or the listing

A plan that reads N monitors of an organization of M can read them in two ways:

| Way | Requests | Why |
| --- | --- | --- |
| By ID | about N/10 | Terraform has at most `-parallelism` reads open (10 by default); a batch carries the reads that wait at the same time |
| The listing | ⌈M/100⌉, whatever N is | 100 monitors per page, with settings and rules |

By ID is cheaper while N < M/10. The provider cannot know N: Terraform does not tell a provider how many resources a command refreshes (nothing in `ConfigureProvider` or `ReadResource` says it), and a `-target` of a few monitors starts exactly like a plan of all of them. When the default was the listing, a `-target` of one monitor in a large organization cost ⌈M/100⌉ requests. `bulk_read = "auto"`, the default since, decides from the reads as they arrive (`nextStepLocked`):

1. **A first batch of one read goes by ID.** One request, the cheapest answer for a `-target` of one monitor in any organization.
2. **A larger batch reads the listing's first page**, the probe. In an organization of up to 100 monitors that is the whole listing: one request in all, or two when the first batch was a single read (step 1, then the probe for the next batch). In a larger one it is the listing's first page should the listing follow, so it is only lost when the plan stays small.
3. **`GET /plan`**, once, tells the number of monitors (`usage.monitors`, the count the listing has). Below 1,000 monitors (fewer than ten pages) the budget of step 4 is zero: the listing follows at once, and the plan costs the listing, `GET /plan` and, after a single first read, one read by ID.
4. **Reads by ID may cost up to a tenth of the listing** (`autoListingShare`): ⌊⌈M/100⌉/10⌋ requests. The batch that would exceed that starts the listing instead (from its second page), and the reads that wait are answered from it.
5. **Monitors this client created are read by ID outside the budget.** In an apply, rules with `adopt_system_rule` list the rules of monitors the same apply created; the listing cannot have them if it started before, and they say nothing about the size of the plan.

What it costs, against the better of the two ways: a plan of up to about 1 % of the organization (a tenth of the listing's requests, `-parallelism` monitors each) pays only for its own monitors, plus the probe and `GET /plan` when it reads more than one batch. A plan of more pays the listing, a tenth of it by ID before, and `GET /plan`: never more than about 110 % of what `organization` costs. The share is the trade-off of an online choice: with a smaller one, smaller plans fall to the listing; with a larger one, plans of the whole organization pay more. The textbook answer (spend as much by ID as the listing costs, then list) is never worse than twice the better way for any N, and is exactly twice for a state of the whole organization, the usual shape of a large state; a tenth keeps that at 10 % and still serves a plan of 1 % of the organization by ID.

What it cannot do: use a pause. The listing that starts on the first read also runs while Terraform is busy without reading (expanding a large `for_each` after a small block was read); `auto` decides only from reads, and lists after the pause (section 15). Spending the key's requests on a listing nobody may need, on the chance of a pause, is what `auto` exists to avoid.

Rejected: reading the state's size from `terraform.tfstate` (the provider does not see the state, and remote backends have no file); choosing by the organization's size alone (a state of the whole organization would pay M/10 requests by ID instead of M/100); a tag-scoped listing (configuration the user must keep in step with the state); a speculative listing in the background (spends the key's requests, shared with other tools and commands, on pages a small plan never reads, and a `-target` would pay it again). `organization` and `by_id` stay as overrides: `by_id` for a state of a few thousand monitors in an organization of tens of thousands, where the listing costs more than the budget can tell.

Two smaller changes came with it:

- **The listing answers a read as soon as the page with its monitor has arrived** (`pageStored`), not after the last page. In a plan of the whole organization this changes little (Terraform's ten reads at a time soon all wait for later pages); it helps a read whose monitor is on an early page.
- **A read by ID takes its turn at the rate limiter before the batch is put together** (`request.tokenTaken`). When requests wait for the limit, the reads that arrive meanwhile go with it. Before, a batch carried the reads of a short window; Terraform comes back with the next read only after it has planned the last one, and under the limit batches of one or two were common.

`TestBulkAutoRequestCounts` (fake API, 10 readers in parallel) checks these bounds for a single read, a small plan, most and all of a large organization, and organizations of one and of a few pages.

## 5. Conventions

### Names

- Resources and data sources: `watchfor_<singular>`; a data source that returns many is plural (`watchfor_locations`).
- Attributes: `snake_case`, the API's field name converted (`schedulingStrategy` → `scheduling_strategy`). Where the API's name is misleading, pick the clear name and say so in the description.
- A reference to another object: `<object>_id`; several: `<object>_ids`.
- Durations are numbers of seconds. Keep the API's name; do not add a unit suffix the API does not have.
- Booleans state a fact (`paused`, `enabled`), not a command.

### IDs and import

- `id` is the API's UUID, `Computed`, `UseStateForUnknown`.
- Validate IDs that the user writes with `uuidValidator{}`.
- Import ID: the UUID, or `<parent_id>/<id>` for a child. Refuse anything else in `ImportState` with a message that shows the format.
- Every resource has `examples/resources/<name>/import.sh`, `import-by-string-id.tf` and `import-by-identity.tf`.
- The identity is declared next to the resource's line in `resources()`: `byID("thing")`, `byIntegerID("thing")`, or an `identitySpec` whose parts are the parts of the import ID, in order (section 13).

### Sets, lists, maps

- **Set** when order means nothing: tags, locations, regions, IDs of members. This is the default for collections of scalars.
- **List** only when order is part of the meaning (notification groups: the first one is special; request headers: sent in order).
- **Nested attributes for collections of objects**: `ListNestedAttribute` for ordered objects, `MapNestedAttribute` for objects with a natural key. They can be assigned from a value (`for` expressions, variables), which a block cannot.
- **A single nested block for a group of optional settings a person writes by hand**, where a misspelled name must be an error: a monitor's `settings { … }`. Terraform and OpenTofu check argument names of a block against the schema; from an object value assigned to a nested attribute they drop unknown names silently. See section 9 for the decision. Do not use list or set blocks; the two exceptions are the on-call lists (section 12) and `check_override` of a home (section 17).
- An empty collection and "not set" are different to Terraform and often the same to the API. If the API returns `[]` for "none", map it to null unless the configuration says `[]` (see `tags` in `monitorFromAPI`).

### Optional, Computed, defaults, plan modifiers

| The attribute… | Schema |
| --- | --- |
| must be given | `Required` |
| is optional, and the server has no default (absent means absent) | `Optional` |
| is optional, and the server picks a value when it is absent | `Optional + Computed`, no `Default`, `UseStateForUnknown` if the value then stays put |
| is set by the server only | `Computed` (+ `UseStateForUnknown` if it never changes) |
| cannot be changed by the API | `RequiresReplace` |

`UseStateForUnknown` keeps a null state value too: the plan then says null, and an apply that returns a value fails. For a computed attribute that is null now and can get a value from an update, use `UseNonNullStateForUnknown`, or decide in `ModifyPlan` when it is unknown (`token` of a host).

### Validation

- Validate what cannot be right whatever the server version: formats (UUID, tag pattern), lengths and ranges the API documents, enums.
- Enums and bounds of monitor settings come from the catalog's JSON Schema, generated. A new enum value on the server needs a catalog refresh and a release.
- Never validate against the API at plan time. Never fail on an unknown value.
- An argument of a single nested block cannot be `Required` in the schema: the framework would ask for it when the block is absent. Make it `Optional`, start its description with "Required.", and put `requiredInBlock{argument: "…"}` (`validators.go`) on the block. Settings blocks built by `internal/settings` do the same check in the resource's `ValidateConfig`.

### Timestamps

`timetypes.RFC3339`, value exactly as the API returned it (UTC with milliseconds). Only timestamps that never change (`created_at`) belong in a resource. `updated_at` and anything about status belong in data sources.

### Credentials

Use `internal/secret` for every credential the API accepts and never returns:

```go
maps.Copy(attrs, secret.Attributes(nil, "password", "Password of the status page."))
```

This adds `password` (sensitive, stored in state), `password_wo` (write-only) and `password_wo_version`. In Create and Update:

```go
action, value := secret.Decide(secret.Input{
	PriorPlain:   state.Password,          // zero value on create
	PriorVersion: state.PasswordWOVersion, // zero value on create
	PlanPlain:    plan.Password,
	PlanVersion:  plan.PasswordWOVersion,
	ConfigWO:     config.PasswordWO, // write-only values exist only in req.Config
}, false)
switch action {
case secret.Set:    // send value
case secret.Remove: // send null
case secret.Keep:   // leave it out of the request
}
```

In Read, keep `password` and `password_wo_version` from prior state and leave `password_wo` null. Never write the API's mask (`secret.Mask`) into a secret attribute. Add the three attributes to `ImportStateVerifyIgnore`.

A value that is not a credential but is masked by the API on read (a request body, a channel's delivery address) is a normal attribute: keep the prior value when the API returns a mask. `secret.IsMask` knows both masks the API uses: `secret.Mask` for monitors and `secret.ChannelMask` for notification channels.

Settings that live in a block built by `internal/settings` get all of this from the engine: mark the field `Secret: true`.

### Descriptions

`MarkdownDescription` on every attribute: what it is, the accepted values, what happens when it is left out. Technical English, short sentences, no marketing. Say "organization". The description is the documentation; there is no other place.

### Errors

```go
addAPIError(&resp.Diagnostics, "create the status page", err) // summary: "Could not create the status page"
```

The detail carries the request, the status and the API's message. Add a dedicated error when the provider knows more than the API says (see the 409 of `watchfor_alert_rule`: it explains system rules and both ways out). Warnings from the API (`warnings`, `config_warnings`) become warning diagnostics.

## 6. Tests

| Kind | Where | Needs |
| --- | --- | --- |
| Unit | `*_test.go` next to the code (`package x` for internals) | nothing: `make test` |
| Acceptance | `internal/provider/*_test.go`, `package provider_test`, names `TestAcc…` | a test API and the CLI: `make testacc` |
| End-to-end | `internal/e2e` | the same |

Acceptance tests run only with `TF_ACC=1`, against `WATCHFOR_API_URL` with `WATCHFOR_API_KEY`. They refuse the production API. Nothing about the test system is in the repository.

Every resource has at least these acceptance tests (see `alert_rule_resource_test.go`):

1. **Lifecycle**: create → import (`ImportStateVerify`) → update in place (assert `ResourceActionUpdate` and that the ID did not change) → drift (change the object through `acctest.Client(t)` in `PreConfig`, expect an update, check the API afterwards) → delete outside Terraform (expect a create) → destroy.
2. **Validation**: `PlanOnly` steps with `ExpectError` for what the provider refuses.
3. **Whatever is special** about the resource: conflicts, write-only attributes, server-assigned values.

Rules:

- Start with `skipUnlessAcc(t)`, use `resource.ParallelTest`.
- Names: `acctest.RandomName()` (`tf-acc-<random>`). Everything a test creates must be findable by that prefix.
- `CheckDestroy` that asks the API and expects 404 (`testAccCheckMonitorsDestroyed`).
- Check the API, not only state: `testAccCheckMonitor`, `testAccCheckRule` and friends read the object back.
- Monitors that target hosts we do not own are created `paused = true`.
- Budget requests: the API allows 60 per minute per key. The provider in tests and `acctest.Client` share one limiter, so tests slow down instead of failing; `-parallel 4` is what `make testacc` uses.

**Sweeper.** Each resource registers its own sweeper in an `init` function of its test file (see `sweep_test.go`), named after the resource, with `Dependencies` for ordering (children before parents). It deletes objects whose name starts with `acctest.NamePrefix` and that are old enough: `acctest.Sweepable(created_at)`, or `acctest.SweepableName(name)` for an object the API gives no creation time (name those with `acctest.TimedName`). Objects that are deleted with their parent need none.

**Examples.** Every `.tf` under `examples/` is applied by `internal/e2e` and must leave an empty plan. An example must therefore be complete (declare its data sources and variables) and creatable on the test system. Variables without a default get a placeholder value from the test; names get a random prefix, so two runs at the same time do not collide on objects whose names are unique. An example with an `action` block runs only where the CLI has actions.

**Organization-wide state.** A test that changes something there is one of per organization cannot run next to another run of itself. Such a test is opt-in by an environment variable and puts back what it changed in `t.Cleanup`; an example that does the same is skipped by `internal/e2e` without the variable (`borrowOrganizationState`, `borrowOrganizationDefaults`). The report schedules (`WATCHFOR_ACC_REPORT_SCHEDULES=1`) run on one leg of the matrix. The default channel and the default contact group (`WATCHFOR_ACC_ORGANIZATION_DEFAULTS=1`) also change what other tests get, and run in a job of their own after the matrix (section 11).

**Request counts.** `internal/e2e/requests_test.go` reads the provider's debug log (one line per API request) and asserts what a refresh costs. Use it when a change touches how often the API is called.

## 7. Documentation

- `examples/resources/watchfor_<name>/resource.tf`, `import.sh`, `import-by-string-id.tf`, `import-by-identity.tf`; `examples/data-sources/watchfor_<name>/data-source.tf`; `examples/actions/watchfor_<name>/action.tf`; `examples/list-resources/watchfor_<name>/list-resource.tfquery.hcl`.
- A resource page is generated from the schema. When a resource needs sections of its own (routing, conflicts), add `templates/resources/<name>.md.tmpl`; start from `notification_channel.md.tmpl`.
- `make generate` writes `docs/`. Commit it. CI fails when it is stale.
- Guides: hand-written ones are `templates/guides/<name>.md`; add a link in `templates/index.md.tmpl`. The monitor guides are generated by `internal/docsgen`; do not edit them.
- A documentation page may not exceed 500 KB (registry limit). The largest monitor resource page is a fraction of that.
- The monitor resources' import and list examples and page templates are generated by `internal/docsgen` (`templates/resources/<type>_monitor.md.tmpl`: the default template in the "Monitors" subcategory). Their usage examples, `examples/resources/watchfor_<type>_monitor/resource.tf`, are written by hand; docsgen fails when one is missing.
- `CHANGELOG.md`: one line per user-visible change under the unreleased version, `* resource/watchfor_<name>: …`.

## 8. Adding a resource or data source

### Checklist

1. **Client**: `internal/client/<objects>.go` with the response struct, create/update bodies and the methods; unit tests only if you add behavior to `do`.
2. **Resource**: `internal/provider/<name>_resource.go` from the skeleton below.
3. **Register**: one line in `resources()` (`internal/provider/resources.go`, with the identity), `dataSources()` (`data_sources.go`) or `actions()` (`actions.go`), in alphabetical order. A resource that an organization has many of also gets a lister and a line in `listResources()` (`list_resources.go`).
4. **Tests**: `<name>_resource_test.go` with the lifecycle and validation tests, and the sweeper `init`. Add the resource's name to the list in `TestProviderSchemaIsValid`.
5. **Examples**: `examples/resources/watchfor_<name>/` (four files); for a list resource `examples/list-resources/watchfor_<name>/list-resource.tfquery.hcl` with a `name_prefix` filter (the end-to-end test points it at its own objects), and the type in `testdata/adopt` and the guide's query file.
6. **Generate**: `make generate`, commit `docs/`.
7. **Changelog**: one line.
8. **Run**: `make lint test`, then `make testacc TESTARGS='-run TestAcc<Name>'` on the oldest supported Terraform, the latest, and OpenTofu (see CONTRIBUTING.md).

Shared files a new resource touches: `resources.go` or `data_sources.go` (one line), `provider_test.go` (one name), `CHANGELOG.md` (one line), and `templates/index.md.tmpl` only for a new guide. Everything else is the resource's own files. Do not edit `types_gen.go`, `docs/` by hand, or another resource's files.

### Resource skeleton

```go
package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                = (*thingResource)(nil)
	_ resource.ResourceWithConfigure   = (*thingResource)(nil)
	_ resource.ResourceWithImportState = (*thingResource)(nil)
)

type thingResource struct {
	client *client.Client
}

func newThingResource() resource.Resource { return &thingResource{} }

type thingModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Color       types.String `tfsdk:"color"` // server picks one when left out
}

func (r *thingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_thing"
}

func (r *thingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A thing. One paragraph: what it is and what depends on it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the thing (UUID).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name, 1–100 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Free text, up to 500 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 500)},
			},
			"color": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "`red`, `green` or `blue`. Left out, the API picks one.",
				Validators:          []validator.String{stringvalidator.OneOf("red", "green", "blue")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *thingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *thingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "A thing is imported by its ID (a UUID). Got: "+req.ID)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *thingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan thingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := client.ThingCreate{Name: plan.Name.ValueString()}
	if known(plan.Description) {
		body.Description = plan.Description.ValueStringPointer()
	}
	if known(plan.Color) {
		body.Color = plan.Color.ValueStringPointer()
	}

	created, err := r.client.CreateThing(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		addAPIError(&resp.Diagnostics, "create the thing", err)
		return
	}
	if problems := thingMismatches(plan, created); len(problems) > 0 {
		// Rule 3: do not keep an object that differs from the configuration.
		if err := r.client.DeleteThing(ctx, created.ID); err != nil {
			state := thingApplied(plan, created)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the thing that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the thing as configured", storedDifferently(problems, "The thing was not created."))
		return
	}
	state := thingApplied(plan, created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *thingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state thingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	thing, err := r.client.GetThing(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read thing "+state.ID.ValueString(), err)
		return
	}
	refreshed := thingFromAPI(thing)
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *thingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state thingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	patch := thingChanges(plan, state)
	if patch.IsEmpty() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	updated, err := r.client.UpdateThing(ctx, state.ID.ValueString(), patch)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update thing "+state.ID.ValueString(), err)
		return
	}
	if problems := thingMismatches(plan, updated); len(problems) > 0 {
		actual := thingFromAPI(updated) // what is on the server, so the next plan shows the difference
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the thing as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next := thingApplied(plan, updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *thingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state thingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteThing(ctx, state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, "delete thing "+state.ID.ValueString(), err)
	}
}

// thingFromAPI maps an API thing to the model.
func thingFromAPI(t *client.Thing) thingModel {
	return thingModel{
		ID:          types.StringValue(t.ID),
		Name:        types.StringValue(t.Name),
		Description: types.StringPointerValue(t.Description), // null when the API has none
		Color:       types.StringValue(t.Color),
	}
}

// thingApplied is the state after a write: the plan, with what only the
// server knows filled in.
func thingApplied(plan thingModel, t *client.Thing) thingModel {
	stored := thingFromAPI(t)
	state := plan
	state.ID = stored.ID
	if plan.Color.IsUnknown() {
		state.Color = stored.Color
	}
	return state
}

// thingMismatches compares what the configuration set with what the API
// stored.
func thingMismatches(plan thingModel, t *client.Thing) []string {
	stored := thingFromAPI(t)
	var out []string
	check := func(name string, want, got attr.Value) {
		if known(want) && !want.Equal(got) {
			out = append(out, fmt.Sprintf("%s: configured %s, the API stored %s", name, want, got))
		}
	}
	check("name", plan.Name, stored.Name)
	check("description", plan.Description, stored.Description)
	check("color", plan.Color, stored.Color)
	return out
}

// thingChanges is the PATCH that takes a thing from have to want.
func thingChanges(want, have thingModel) client.ThingUpdate {
	var patch client.ThingUpdate
	if !want.Name.Equal(have.Name) {
		patch.Name = client.Value(want.Name.ValueString())
	}
	switch {
	case want.Description.IsNull() && !have.Description.IsNull():
		patch.Description = client.Null[string]() // removed from the configuration
	case known(want.Description) && !want.Description.Equal(have.Description):
		patch.Description = client.Value(want.Description.ValueString())
	}
	if known(want.Color) && !want.Color.Equal(have.Color) {
		patch.Color = client.Value(want.Color.ValueString())
	}
	return patch
}
```

### Data source skeleton

`internal/provider/locations_data_source.go` is the reference: a model with the filter attributes (`Optional`) and the results (`Computed`), `Configure` with `dataSourceClient`, and a `Read` that calls the client, filters, sorts the result (a stable order keeps plans quiet) and sets state. A data source may expose volatile fields (status, timestamps) that a resource must not.

A data source for one object takes `id` or the exact `name` (exactly one of them; `datasourcevalidator.ExactlyOneOf`) and fails with a clear error when nothing, or more than one object, matches. `monitor_data_source.go` is the reference. The API's search is a substring match, so the exact match is made in the client (`FindMonitorsByName`).

An example with a data source is applied by `internal/e2e` and must leave an empty plan: do not put a status attribute into an output, it changes between the apply and the plan.

## 9. Monitors

Every monitor type is its own resource, `watchfor_<type>_monitor` (`monitor_spec.go`): the attributes every monitor has and one `settings` block with the settings of that type. Nothing is written per type: the resources, their schemas, list resources and documentation are built from the catalog snapshot and the table generated from it. The GAP lists in `monitor_spec.go` say which types differ in their common attributes (heartbeat: no `target`, `interval`, `locations`; `ports` and `safe_browsing`: read-only `locations`).

**Why a resource per type.** The monitor was first one resource with a block per type (`http { … }`, `dns { … }`, 33 blocks). Terraform and the plugin framework handle every attribute and block of every instance on every plan, set or not, and a plan of thousands of monitors spent most of its work and memory on blocks that were not set (section 16). A resource per type is as wide as its type. It also makes the schema say what each type takes: `target` and `locations` are required where they are needed, a heartbeat has no `target`, and a block of another type's settings is an error at validate time. The cost: 35 resources and 35 list resources in the documentation, and a data-driven configuration with several types needs a resource per type (`examples/guides/monitors-from-a-map`). The generic `watchfor_monitor` and `watchfor_monitors` data sources find monitors of every type and return each one's type.

- **One code path.** `monitorResource` holds a `monitorSpec`; `monitorModel` has every attribute any type has, and `spec.toObject` / `spec.fromObject` convert between it and the type's state object (`Plan.Get` into a `types.Object`, no struct per type). A type's attributes that it does not have stay null in the model and are never in its state.
- **Import** checks the monitor's type: an ID of another type's monitor is an error that names the right resource.

**Why a block.** The settings were first a single nested attribute (`http = { … }`), which is what current guidance prefers. Terraform 1.11.4, 1.17.3 and OpenTofu 1.13.11 all accept `http = { timeoutSeconds = 5 }` without a message and drop the unknown name: the monitor then checks something other than what was written. For a monitoring product that is not acceptable. A single nested block has the same state shape (an object, null when absent; subset semantics unchanged) and its argument names are checked at validate time, with a "did you mean" hint. The cost: a block cannot be assigned from a value, so data-driven configurations use `dynamic` blocks (`examples/guides/monitors-from-a-map`). Inside the block, lists and maps of objects (`request_headers`, `assertions`, `metadata`, `seo.expect`) stay nested attributes; a misspelled optional name at that level is still dropped silently, which the resource documentation says once.

- **Source of truth**: `internal/catalog/monitor_types.json`, a snapshot of `GET /meta/monitor-types?include=schema`. `make catalog` refreshes it from `WATCHFOR_CATALOG_URL` (the API the provider is tested against; the production API without the variable). `TestSnapshotMatchesLiveCatalog` compares the snapshot with that same API and runs only when the variable is set (nightly, with the test system's address): unit tests do not use the network, and do not fail because the production catalog and the test system's differ. While the live API does not serve `?include=schema`, the refresh takes everything else from the live catalog and keeps the JSON Schemas of the committed snapshot; a field that is new on the server then has no schema and makes `make generate` fail until the API serves schemas or the field gets an entry in the overrides.
- **Generator**: `internal/monitortype/gen` writes `types_gen.go`: for every type the list of settings with attribute name, API key, kind (from the JSON Schema), bounds, enums, nested shape, secret flag and description. Run by `make generate`.
- **Overrides**: `internal/monitortype/gen/overrides.go` is the only hand-maintained part. Every table says which gap in the catalog it fills. The generator fails on an entry that matches nothing, so the file cannot rot.
- **Engine**: `internal/settings` builds the block schema from the table (`Type.Block`) and converts between the settings object and the API's `config` (`Expand`, `ExpandChanges`, `Flatten`, `Mismatches`). Nothing in it is specific to one type, or to monitors: notification channels use it with a table written by hand. Its tests are in `internal/monitortype`, where the real tables are.
- **Write-only twins of nested values**: `writeOnlyTwins` in the overrides gives a string inside a list of objects (a header or metadata `value`) a write-only form, `value_wo` with `value_wo_version` (`secret.Twin`). The plain value is read back and not sensitive: Terraform writes sensitive values as `null` into generated configuration, and a header without its value is invalid. The engine sends the write-only value from the configuration whenever the list is sent, and keeps the plain value null and the version on refresh.

A new config key on the server: `make catalog`, review the diff of `types_gen.go` and `docs/`, add a changelog line, release. A key removed or renamed on the server is a breaking change of the provider: do not regenerate it away without a deprecation.

`config_json` is the escape hatch for a key the server has and the released provider does not: it accepts only keys without an attribute.

Default alert rules can depend on a setting: the catalog marks them with `requires_config` (a key and a value), and the API creates such a rule only for a monitor whose config has that value (`DefaultAlertRule.AppliesTo`). The monitor types guide shows the condition with the argument's name, and the `watchfor_monitor_types` data source returns it. Tests that check a monitor's default rules compare with the rules that apply to its config, never with a fixed number.

Alert rule metrics: the API stores `ns.name` as `metrics['ns.name']`. `catalog.SameMetric` decides whether two spellings are one metric; state keeps the configuration's spelling.

## 10. Notification channels

`watchfor_notification_channel` is one resource for all 16 channel types, built like the monitor: a block per type, from a table of `settings.Type`.

- **The table is written by hand** (`notification_channel_types.go`). The API has no schema for channel settings. What keeps the table honest is the acceptance test `TestAccChannelTypesMatchTheAPI`: the API names the settings of a type, and which are required, when it refuses an unknown one, and the test compares that sentence with the table. A new channel type or setting on the server fails the test; add it to the table, to `channelSettings` and its `object` method, and to `testdata/all-channel-types`.
- **Required settings.** An argument of a block cannot be required in the schema (the framework would demand it when the block is absent). `ValidateConfig` checks the required settings that are not credentials. Required credentials are checked in `ModifyPlan`, which sees the state: a new channel needs them, an imported channel has them on the server and need not have them in the configuration, and a credential the configuration has set cannot be removed.
- **Masks.** The API returns `__redacted__` for credentials and for the address `server_url`. Credentials are never read. `server_url` is a plain attribute that keeps the configured value; on import the mask itself is stored, and the API reads it back as "keep". A webhook channel's `url` and an ntfy `topic` are credentials (sensitive, write-only twin, never read back): a webhook URL often carries a token, and anyone who knows an ntfy topic on a public server can read it (security review 2026-12-06).
- **Resending credentials.** The API refuses to deliver a stored credential to a new address. `ExpandChanges` sends every credential of the block whenever a setting changes, which covers it, also for write-only values (they are in `req.Config` during apply).
- **The default flag** (`is_default`) is read-only on a channel; see section 11.
- **IDs** are integers: `types.Int64` in the schema, a decimal string as import ID.
- **Warnings** of the API (`warnings[]` on create and update) become warning diagnostics.

The action `watchfor_send_test_notification` (`send_test_notification_action.go`) is the pattern for an action: schema, `Configure` with `actionClient`, `Invoke` with progress messages, errors through `addAPIError`. Actions need Terraform 1.14; the provider still loads on older versions and on OpenTofu, which ignore the action schemas. Acceptance tests of an action start with `skipWithoutActions(t)` and `tfversion.SkipBelow(tfversion.Version1_14_0)`. See section 14 for the other actions.

## 11. Settings there is one of: the organization's defaults

An organization has exactly one default notification channel and one default contact group. Each can be moved to another object and never cleared, and the object that holds it cannot be deleted.

They were first modeled as an attribute of the object (`is_default` on the channel). That does not fit:

- two resources can claim the flag, and every apply then moves it to whichever was applied last;
- none can give it up, so `is_default = false` is a statement the provider cannot make true, only check;
- configuration generated by an import contains `is_default = false` for every object but one;
- moving the flag between two managed objects depends on the order in which Terraform applies them.

So each is a resource of its own that only points: `watchfor_default_notification_channel { channel_id }` and `watchfor_default_contact_group { contact_group_id }` (`organization_defaults_resources.go`). `is_default` on the channel and the group is computed.

- **Create and update** send `isDefault: true` for the object and check the answer.
- **Read** asks for the object in the state (one request). When it is no longer the default, the list says which one is, and the plan shows the move as drift.
- **Delete does nothing in WatchFor**, and says so in a warning. There is no "no default", and restoring the previous default would be a guess: it may be gone, and the current one may have been chosen on purpose. This is the same choice `github_branch_default` and similar resources make.
- **Import** takes the fixed ID `default`.
- The computed `is_default` of a channel or group is planned from the state (not "known after apply") and is stale for the rest of an apply that moves the default; the next refresh corrects it. Nothing depends on it.

**Tests** of these two resources, and the examples that contain them, change what every other test of the organization gets when it creates a monitor or channel without naming a group. They run only with `WATCHFOR_ACC_ORGANIZATION_DEFAULTS=1`, when nothing else uses the organization (in CI: a job after the matrix), and put the defaults back.

## 12. On-call

Three resources and a read-only view of the members (`on_call_*.go`, `escalation_policy_resource.go`, `member_data_sources.go`).

- **IDs.** Schedules, overrides and policies have integer IDs (`parseIntegerID`); members have UUIDs, lower-case (`memberIDValidator`).
- **Ordered lists are blocks.** `layer`, `step` and `target` are list nested blocks: the order of the blocks is the order the API takes, and the names of a block's arguments are checked (section 9, "Why a block"). The API replaces `layers` and `steps` as a whole; the resources send the whole list when it differs.
- **No computed values inside the lists.** What the API fills in is left out of the state instead of read back: `interval_days` of a daily or weekly rotation (always 1 and 7), restrictions that restrict nothing, the empty `days` that means every day. `handoff_time` is required for the same reason: a default inside a list element would be "known after apply" on every change of the list.
- **Time zones** are checked at plan time against `internal/tz`, a generated list of the names in the Go toolchain's tz database (`go generate ./internal/tz` after a Go upgrade; not part of `make generate`, because the result depends on the Go release). The standard library cannot do this check: on a file system that ignores case it loads `america/new_york`, which the API refuses. A zone added to the tz database after the provider was built is refused by the provider until it is rebuilt; that happens about once a year.
- **Instants** (`from`, `until` of an override) are `timetypes.RFC3339` with `sameInstantModifier` before `RequiresReplace`: the type's own semantic equality covers `…:00Z` against `…:00.000Z`, the modifier covers another offset.
- **Force is never implied.** `force_disable` and `force_destroy` on a schedule, `force_destroy` on a policy: the query parameter is sent only for the request the attribute is about, and only when the state says so.
- **An override that has ended** is not in the API any more (there is no request that reads one; the schedule lists running and upcoming ones). `Read` keeps the state as it is when the override is not listed and its `until` has passed, and removes the resource when it is not listed before that. Creating an override that has already ended is refused in `ModifyPlan`, not in a validator, so that a configuration with an old override still validates.
- **A deleted target** of a step comes back without a name. `escalationStepsFromAPI` leaves it out of the state, so that the plan shows it as missing.
- **Warnings.** A new policy always answers "no contact group uses this policy yet"; the group can only follow. That warning is not passed on from `Create`. Warnings of updates and of schedules are.
- **Names carry the time in tests.** Schedules and policies have no creation time in the API. `acctest.TimedName` puts it into the name, and their sweepers use `acctest.SweepableName`.
- **Schedule slots.** A plan allows a handful of schedules. On-call acceptance tests are not parallel (`resource.Test`), and the end-to-end test runs examples with a schedule one at a time.

## 13. Identity and list resources

**Identity.** Every resource has one: `organization_id` and the parts of its import ID, as typed attributes (`id`; `monitor_id` + `id`; `schedule_id` + `id`; `name` of a variable; `frequency` of a report schedule; only `organization_id` for the two defaults). Terraform and OpenTofu 1.12+ store it next to the state and import by it.

- **Derived, not set.** `identifiedResource` (`identity.go`) wraps every resource in `resources()`. After the resource's own Create, Read or Update it reads the ID attributes from the state the resource wrote and sets the identity from them; nothing when the state is gone or an ID is unknown. A resource never touches its identity, so no code path can forget it (the framework fails a read that returns a state without one).
- **Import by identity** is turned into the import ID (`identitySpec.importID`) and handed to the resource's own `ImportState`: one place validates IDs, and both ways of importing give the same messages. An `organization_id` other than the provider's is refused before anything is read; left out, it is the provider's.
- **The wrapper forwards `ModifyPlan` and `ValidateConfig`** where the resource has them and does nothing where it has not, which is what the framework does when they are absent. A resource that adds another optional interface (`UpgradeState`, `MoveState`, `ConfigValidators`) needs it forwarded in `identity.go`; `TestProviderSchemaIsValid` fails for a resource without an identity.
- **No identity upgrade yet.** The identity schema is version 0. Changing it (renaming a part) needs `UpgradeIdentity` and is a breaking change of import blocks people have written.

**List resources** (`list_resources.go`, Terraform 1.14+, `terraform query`): a `lister` per resource (for monitors, per monitor type, with the type sent to the API as a filter) gives the filters of the `list` block and one listing request; the result is each object's identity and a display name. With `include_resource` (which `-generate-config-out` sets) each object is read by the resource's own `Read` with a state that has nothing but the ID attributes, exactly as after `terraform import`: the generated configuration is the import's generated configuration, and the end-to-end test `TestAdoptExisting` checks that the plan after it has nothing but imports. Monitors and alert rules are answered from the bulk read: the objects are read one at a time, so the monitors found are read by ID first, 100 per request (`PrefetchMonitors`; `lister.monitors`, and inside the alert rule lister); every other object costs one GET. Filters: `name_prefix` everywhere (client-side, exact prefix; for monitors also sent as `q`), server-side filters where the API has them, and `is_default` for the two kinds of object there is a default of, which cannot be deleted.

Listed: monitors (one list resource per type), alert rules, notification channels, contacts, contact groups, maintenance windows, status pages, on-call schedules, escalation policies, homes (as their settings and as their alerting), groups of sandboxes. Not listed (imported by ID or identity): hosts (the token cannot be read back), keys of groups of sandboxes (the key cannot be read back), variables (a secret's value cannot be read back), status page components and announcements, on-call overrides, report schedules, the defaults.

## 14. Actions

Five actions (`*_action.go`, `monitor_actions.go`): `send_test_notification`, `check_now`, `pause_monitors`, `resume_monitors`, `complete_maintenance_window`. Rules they follow:

- **An action is a verb the configuration cannot express as a state.** "Paused until the configuration says otherwise" is `paused` on the monitor; "paused for this migration" is the action. The [Actions guide](guides/actions.md) has the table for users.
- **Monitor selection** is `monitor_ids` or `tag`, exactly one (`monitorSelectionValidators`). A tag that matches nothing is an error. IDs are sent sorted and de-duplicated, in chunks of 100 (`POST /monitors/bulk`); unknown IDs (`skipped`) are an error after the others were done.
- **Every POST has an idempotency key**, made once per request, so a retry after a lost answer replays it. The check-now budget (a `429` with `next_allowed_at`) is not the request rate limit: the client returns it at once and does not pause the key (`client.go`, `TestCheckNowOverBudgetIsNotRetried`).
- **`check_now` with `wait_for_result`** reads the newest check before the dispatch and waits for the first check after it, polling every 5 s up to `timeout_seconds`. `success = false` (the probe got no answer) fails the action; what the answer contained is the alert rules' business.
- **`complete_maintenance_window`** treats `409` (not running) as a warning: a pipeline that runs twice, or a window that ran out, must not fail.
- **An action never changes state.** The resources must stay without a difference after an action: `paused` is Optional+Computed and taken from the API when the configuration leaves it out; a completed window reads back as configured. The acceptance tests check the plan after each action.
- **Self-reference.** Terraform 1.17 reports `action reference cycle` on the next plan that changes a resource whose own `action_trigger` runs an action that refers to it (Terraform 1.14 does not; 1.17 offers `caller` instead, which 1.14 does not know). Examples therefore trigger from a `terraform_data` resource, and tests select by tag.

## 15. Known limits

- **A misspelled optional name inside a list or map of objects is not reported** (`assertions = [{ source = "header", propertty = "x", operator = "exists" }]` is accepted and the name dropped). This is how Terraform and OpenTofu convert object values; the provider never sees the extra name. Argument names of the settings block itself are checked.
- **OpenTofu's `-generate-config-out`** (seen with 1.13.11) fails with "Invalid expression" for a monitor whose `seo.expect` map is set. Terraform is not affected.
- **The monitor of a host** is not in `GET /monitors`, not even by ID, and `GET /monitors/{id}` answers 404 for it; its alert rules exist. The bulk reader does not take an ID that no bulk answer has for deleted: it remembers the ID and reads such objects one by one (`bulk.go`, "Not listed"). A deleted monitor therefore costs one extra request per refresh.
- **The monitor of a group of sandboxes** is not in `GET /monitors` either, and its rules are read one by one in the same way. The alert rule list resource starts from the listed monitors, so it finds no rules of hosts and of groups. The `sandbox.…` metrics are not in the monitor type catalog; the guide lists them by hand (`templates/guides/sandboxes.md.tmpl`).
- **Bulk reads** use `GET /monitors?include=config,alert_rules` and `?ids=…` (section 4, "Bulk reads: by ID or the listing"). On an API without `include` the client falls back to single GETs after one refused request per process; that path is unit-tested with a fake server. `TestRefreshRequestCount` measures a refresh with the real CLI against the API, for `organization` and for the default. What `auto` costs is a formula, not a guess: a plan of a small part of a large organization pays for its own monitors; a plan of most of it pays the listing (⌈M/100⌉) and up to ⌊⌈M/100⌉/10⌋ reads by ID and `GET /plan` before it. The price of deciding online is a pause: when Terraform reads a small block of monitors first and then spends a long time expanding a large `for_each` before its next read, the listing that starts on the first read (`organization`) runs during that pause, while `auto`, having seen only a few reads (which is also what a small state looks like), lists after it. A state that manages (nearly) the whole organization sets `bulk_read = "organization"`; the guides say so.
- **Notification channels are read one by one.** The API has no bulk read for them; an organization has at most 100.
- **A channel's delivery address and credentials cannot be checked for drift**, and are not imported: the API masks both.
- **On-call schedules and escalation policies have no creation time** in the API; overrides cannot be read one by one, and an ended one cannot be read at all.
- **Actions and list resources do not exist in OpenTofu** (seen with 1.13) or in Terraform before 1.14. OpenTofu 1.13 loads the provider with both declared, stores identities and imports by identity (`TestAdoptExisting`); a configuration with an `action` block is an error there.
- **Identity needs Terraform or OpenTofu 1.12.** Terraform 1.11 ignores it; everything else works.
- **`moved` across resource types** is not supported (no resource implements `MoveState`); OpenTofu up to 1.13 would refuse it anyway for types with an identity. `moved` within one type works on every CLI.
- **Generating configuration for non-monitor objects** costs one GET per object, under the key's rate limit.
- **Credentials and masked values** cannot be checked for drift.
- **`config_json` is not imported.**

## 16. Large configurations

What a plan of thousands of monitors costs is mostly per-instance work in Terraform and in the provider, not requests. `TestScaleWithStub` (`internal/stubapi`, `WATCHFOR_SCALE=1`) measures wall time and memory of large plans against an in-memory stand-in for the API.

- **Schema width is the cost.** The plugin framework walks every attribute of every instance on every call: validation of every attribute, a plan-modifier pass that writes each top-level attribute and block back into the plan, conversions of the whole object. With one resource for 35 types (33 settings blocks, about 300 attributes, almost all null) that was several times what a resource with one block costs. That is why each monitor type is its own resource (section 9).
- **Trace logs are off by default** (`main.go`, `quietSDKLogs`): the framework's and the protocol's logs default to TRACE and were a large share of the provider's and Terraform's CPU in a large plan, for lines Terraform drops. Any `TF_LOG` variable restores them.
- **Plan logic touches single attributes** (`monitorResource.ModifyPlan`, `ValidateConfig`): it returns at once for a plan without changes and reads only the attributes it needs, never the whole model. Everything else is the schema's plan modifiers.
- **Validators of credentials run only for set values** (`secret.onlyWhenSet`).
- **GC target 50 %** (`main.go`, `tuneGC`) unless `GOGC` is set. A plan of thousands of monitors allocates far more short-lived memory in the provider than stays live, and the plugin server keeps a little state per RPC for the life of the process (an upstream matter, not this provider's code). A lower target lowers the provider's peak memory at the same wall time.
- **Bulk-read entries are released** after the read that takes them (`bulkReader.takeMonitor`); the rules stay for the rule reads.
- **Every new attribute and block adds to this.** Prefer an attribute inside an existing block to a new top-level one, and run `TestScaleWithStub` before and after a schema change that adds many attributes.

## 17. Homes

A home is one Home Assistant install. Home Assistant registers it (`POST /homes`) and owns its list of checks (`PUT /homes/{id}/checks`). A home that Terraform created would never report, and a check that Terraform wrote would be overwritten by the next update from Home Assistant. So `internal/client/homes.go` has no method that creates or deletes a home or writes its checks, and it must not get one. Tests register their home in `internal/acctest/homes.go`.

- **Two resources that take over** (`home_settings_resource.go`, `home_alerting_resource.go`), like the defaults of section 11: they point at something that exists by `home_id`, and destroying them changes nothing in WatchFor and says so in a warning. They are two because the API has two objects, and because one set of alerting for many homes and a name or quiet window per home are managed apart.
- **Only what the configuration sets is managed.** Every setting is Optional+Computed, planned from the state when it is left out. Requests are built from the configuration, not from the plan, and the answer is checked for those fields only (`homeAlertingMismatches`).
- **Rows are single blocks**, one per row the API has, so that a misspelled row or argument is an error. A row without a block is null in the state. An empty block is refused: it manages nothing.
- **`check_override` is a set block.** The checks of a home are not known to the schema, order has no meaning, and the names of the arguments must be checked. Its arguments are Optional and not Computed: a value the API fills in inside a set element changes the identity of the element.
- **One field of an override cannot be removed in the API**; a `PATCH` adds fields or clears the whole override. `homeAlertingChanges` therefore clears and writes again when a field is taken out of a block, and keeps the fields that others set. This takes at most two requests. The keys are checked against the home before the first one.
- **`checks_without_override`** is how a configuration says that a check has no override. Without it an override made in the dashboard is neither shown nor removed.
- **`id` is the home's ID and marks an import**: it is null only between the import and the first read, which then loads every row and every override (`homeAlertingFromAPI`). Later reads refresh what the state has.
- **No quiet window** is `null` in the API and `""` in both arguments: null in a configuration means "not managed".
- **Homes that are switched off.** An API without homes answers `404` with "Unknown API path" for all of these requests. The client returns `ErrHomesUnavailable` then, which is an error; it must not look like a deleted home and empty the state.

**Tests.** A plan has room for a few homes only. Tests with a home are not parallel (`resource.Test`), `acctest.RegisterHome` waits for room, and the end-to-end test registers the homes an example looks up by name and runs these examples one at a time (`internal/e2e/homes_test.go`).

## 18. Sandboxes

A group of sandboxes is created, changed and deleted by Terraform; the sandboxes in it are not. They appear when `sandhopper` reports from inside them, live for minutes and are data, so there is no resource and no data source for a single one.

- **`sandbox_provider`** is the API's `provider`. Terraform reserves `provider` as a meta-argument of every resource and data source. The API takes it on create only, so a change replaces the group; the description says that this deletes the history.
- **The first key is revoked.** `POST /sandbox-groups` always makes a key ("First key") and returns it once. Kept, it would be a working key that no configuration shows and that takes one of the five places. `revokeFirstKey` runs directly after the create, before anything else can fail; when the revoke fails, a warning names the key.
- **`paused` takes a second request on create**, because the API does not accept it there. When that request fails, the group stays in the state, tainted.
- **`watchfor_sandbox_key` keeps the key in the state**, like the token of a host. An ephemeral resource would make a new key in every run: the API can make a key and cannot read one. A lost answer is handled in the client: the replay of a create has no key in it, so `CreateSandboxKey` revokes that key and makes another one.
- **Names** are cleaned by the API (spaces, line breaks, invisible characters). `sandboxNameValidator` refuses a name that would be stored differently and names the stored form, so that the plan fails and not the apply.
- **Alert rules** are ordinary `watchfor_alert_rule` resources: a group has a monitor with the same ID.
- **Live numbers are in the data sources only**, and the parts of `GET /sandbox-groups/{id}` that are an analysis (size advice, costs, addresses) are left out.
- **Sandboxes that are switched off.** As for homes, the 404 "Unknown API path" becomes an error (`ErrSandboxesUnavailable`) and never a deleted group.

**Tests.** `sandbox_test.go` runs the resources over the plugin protocol against a fake API (`sandbox_fake_test.go`), without a CLI. The acceptance tests are not parallel and need sandboxes on the test system and room for two groups per run in the plan of the test organization.
