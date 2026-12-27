package provider_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/provider"
)

// These tests run the provider in the test process against a fake API, over
// the plugin protocol Terraform speaks: identity on read and import, and a
// list resource with and without the objects themselves. The real CLI and
// API are covered by the end-to-end test TestAdoptWithQuery.

const (
	fakeOrg      = "11111111-2222-4333-8444-555555555555"
	fakeContactA = "aaaaaaaa-0000-4000-8000-000000000001"
	fakeContactB = "aaaaaaaa-0000-4000-8000-000000000002"
)

type fakeAPI struct {
	server *httptest.Server
	gets   atomic.Int64 // GET /contacts/{id}
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{}
	contacts := map[string]map[string]any{
		fakeContactA: {"id": fakeContactA, "name": "team-alice", "email": "alice@example.com", "phone": nil},
		fakeContactB: {"id": fakeContactB, "name": "other-bob", "email": "bob@example.com", "phone": "+1 555 0100"},
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		switch {
		case path == "/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"organization": map[string]any{"id": fakeOrg, "name": "Test", "slug": "test"}, "scope": "write"})
		case path == "/contacts":
			_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{contacts[fakeContactA], contacts[fakeContactB]}, "has_more": false})
		case strings.HasPrefix(path, "/contacts/"):
			f.gets.Add(1)
			c, ok := contacts[strings.TrimPrefix(path, "/contacts/")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "not_found", "message": "not found"}})
				return
			}
			_ = json.NewEncoder(w).Encode(c)
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "not_found", "message": "unknown path " + path}})
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

// objectOf builds a value of a schema's object type: the given attributes,
// null for every other one.
func objectOf(t *testing.T, schema *tfprotov6.Schema, values map[string]tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()
	typ := schema.ValueType().(tftypes.Object)
	all := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		if v, ok := values[name]; ok {
			all[name] = v
		} else {
			all[name] = tftypes.NewValue(at, nil)
		}
	}
	dv, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, all))
	if err != nil {
		t.Fatal(err)
	}
	return &dv
}

func configuredServer(t *testing.T, api *fakeAPI) (tfprotov6.ProviderServer, *tfprotov6.GetProviderSchemaResponse) {
	t.Helper()
	return configuredServerAt(t, api.server.URL)
}

// configuredServerAt configures the provider for a fake API at url.
func configuredServerAt(t *testing.T, url string) (tfprotov6.ProviderServer, *tfprotov6.GetProviderSchemaResponse) {
	t.Helper()
	t.Setenv("WATCHFOR_API_KEY", "")
	server, err := providerserver.NewProtocol6WithError(provider.New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{
		Config: objectOf(t, schemas.Provider, map[string]tftypes.Value{
			"api_key":  tftypes.NewValue(tftypes.String, "wf_live_0123456789abcdef0123456789abcdef01234567"),
			"base_url": tftypes.NewValue(tftypes.String, url+"/api/v1"),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Fatalf("configure: %s: %s", d.Summary, d.Detail)
	}
	return server, schemas
}

func identityOf(t *testing.T, server tfprotov6.ProviderServer, typeName string, data *tfprotov6.ResourceIdentityData) map[string]tftypes.Value {
	t.Helper()
	if data == nil || data.IdentityData == nil {
		t.Fatal("no identity")
	}
	schemas, err := server.GetResourceIdentitySchemas(context.Background(), &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := data.IdentityData.Unmarshal(schemas.IdentitySchemas[typeName].ValueType())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]tftypes.Value{}
	if err := v.As(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func str(t *testing.T, v tftypes.Value) string {
	t.Helper()
	var s string
	if err := v.As(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestListResourceFindsObjectsWithIdentity(t *testing.T) {
	api := newFakeAPI(t)
	server, schemas := configuredServer(t, api)
	ctx := context.Background()
	listSchema := schemas.ListResourceSchemas["watchfor_contact"]
	// tfprotov6.ListResourceServer, without the interface that adds it to
	// ProviderServer, which is deprecated.
	lister, ok := server.(tfprotov6.ListResourceServer)
	if !ok {
		t.Fatal("the provider server does not serve list resources")
	}

	// Identities only: one listing request, no reads.
	stream, err := lister.ListResource(ctx, &tfprotov6.ListResourceRequest{
		TypeName: "watchfor_contact",
		Config:   objectOf(t, listSchema, map[string]tftypes.Value{"name_prefix": tftypes.NewValue(tftypes.String, "team-")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	var results []tfprotov6.ListResourceResult
	for r := range stream.Results {
		for _, d := range r.Diagnostics {
			t.Fatalf("list: %s: %s", d.Summary, d.Detail)
		}
		results = append(results, r)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results with name_prefix team-, want 1", len(results))
	}
	if results[0].Resource != nil {
		t.Error("a resource object was returned although it was not asked for")
	}
	identity := identityOf(t, server, "watchfor_contact", results[0].Identity)
	if str(t, identity["id"]) != fakeContactA || str(t, identity["organization_id"]) != fakeOrg {
		t.Errorf("identity = %v, want contact A of the fake organization", identity)
	}
	if !strings.Contains(results[0].DisplayName, "team-alice") {
		t.Errorf("display name %q does not name the contact", results[0].DisplayName)
	}
	if n := api.gets.Load(); n != 0 {
		t.Errorf("%d single reads without include_resource, want 0", n)
	}

	// With the objects: each is read as an import reads it; the limit holds.
	stream, err = lister.ListResource(ctx, &tfprotov6.ListResourceRequest{
		TypeName:        "watchfor_contact",
		Config:          objectOf(t, listSchema, nil),
		IncludeResource: true,
		Limit:           1,
	})
	if err != nil {
		t.Fatal(err)
	}
	results = nil
	for r := range stream.Results {
		for _, d := range r.Diagnostics {
			t.Fatalf("list: %s: %s", d.Summary, d.Detail)
		}
		results = append(results, r)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results with limit 1", len(results))
	}
	if results[0].Resource == nil {
		t.Fatal("no resource object with include_resource")
	}
	state, err := results[0].Resource.Unmarshal(schemas.ResourceSchemas["watchfor_contact"].ValueType())
	if err != nil {
		t.Fatal(err)
	}
	attrs := map[string]tftypes.Value{}
	if err := state.As(&attrs); err != nil {
		t.Fatal(err)
	}
	if str(t, attrs["name"]) != "team-alice" || str(t, attrs["email"]) != "alice@example.com" || !attrs["phone"].IsNull() {
		t.Errorf("resource object = %v", attrs)
	}
}

func TestImportByIdentity(t *testing.T) {
	api := newFakeAPI(t)
	server, _ := configuredServer(t, api)
	ctx := context.Background()
	identitySchemas, err := server.GetResourceIdentitySchemas(ctx, &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		t.Fatal(err)
	}
	identityType := identitySchemas.IdentitySchemas["watchfor_contact"].ValueType().(tftypes.Object)
	identity := func(org *string) *tfprotov6.ResourceIdentityData {
		var orgValue tftypes.Value
		if org == nil {
			orgValue = tftypes.NewValue(tftypes.String, nil)
		} else {
			orgValue = tftypes.NewValue(tftypes.String, *org)
		}
		dv, err := tfprotov6.NewDynamicValue(identityType, tftypes.NewValue(identityType, map[string]tftypes.Value{
			"id": tftypes.NewValue(tftypes.String, fakeContactB), "organization_id": orgValue,
		}))
		if err != nil {
			t.Fatal(err)
		}
		return &tfprotov6.ResourceIdentityData{IdentityData: &dv}
	}

	// Without the organization: the provider's.
	resp, err := server.ImportResourceState(ctx, &tfprotov6.ImportResourceStateRequest{TypeName: "watchfor_contact", Identity: identity(nil)})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Fatalf("import: %s: %s", d.Summary, d.Detail)
	}
	if len(resp.ImportedResources) != 1 {
		t.Fatalf("imported %d resources", len(resp.ImportedResources))
	}

	// Another organization: refused before anything is read.
	other := "99999999-2222-4333-8444-555555555555"
	resp, err = server.ImportResourceState(ctx, &tfprotov6.ImportResourceStateRequest{TypeName: "watchfor_contact", Identity: identity(&other)})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Diagnostics) == 0 || !strings.Contains(resp.Diagnostics[0].Summary, "another organization") {
		t.Errorf("diagnostics = %v, want the import of another organization's object refused", resp.Diagnostics)
	}

	// An identity whose ID is not a UUID: the resource's own message.
	bad, err := tfprotov6.NewDynamicValue(identityType, tftypes.NewValue(identityType, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, "nope"), "organization_id": tftypes.NewValue(tftypes.String, nil),
	}))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = server.ImportResourceState(ctx, &tfprotov6.ImportResourceStateRequest{
		TypeName: "watchfor_contact", Identity: &tfprotov6.ResourceIdentityData{IdentityData: &bad},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Diagnostics) == 0 || !strings.Contains(resp.Diagnostics[0].Detail, "UUID") {
		t.Errorf("diagnostics = %v, want the resource's import ID message", resp.Diagnostics)
	}
}

// An object deleted outside Terraform is removed from the state by Read. The
// framework still wants an identity after the read; Terraform 1.11, and a
// state written before identities existed, send none. The read must not
// fail with "Missing Resource Identity After Read".
func TestReadOfADeletedObjectWithoutStoredIdentity(t *testing.T) {
	api := newFakeAPI(t)
	server, schemas := configuredServer(t, api)
	deleted := "aaaaaaaa-0000-4000-8000-0000000000ff"
	resp, err := server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{
		TypeName: "watchfor_contact",
		CurrentState: objectOf(t, schemas.ResourceSchemas["watchfor_contact"], map[string]tftypes.Value{
			"id":    tftypes.NewValue(tftypes.String, deleted),
			"name":  tftypes.NewValue(tftypes.String, "gone"),
			"email": tftypes.NewValue(tftypes.String, "gone@example.com"),
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Errorf("read: %s: %s", d.Summary, d.Detail)
	}
	state, err := resp.NewState.Unmarshal(schemas.ResourceSchemas["watchfor_contact"].ValueType())
	if err != nil {
		t.Fatal(err)
	}
	if !state.IsNull() {
		t.Errorf("the deleted contact is still in the state: %v", state)
	}
}
