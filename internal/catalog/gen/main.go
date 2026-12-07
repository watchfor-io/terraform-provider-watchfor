// Command gen maintains what is derived from the monitor type catalog.
//
//	go run ./internal/catalog/gen snapshot   # refresh monitor_types.json from the live API
//
// It needs network access and is what `go generate ./internal/catalog` and
// `make catalog` run. Everything derived from the snapshot (the typed monitor
// settings, the documentation) is generated offline by `make generate`.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "catalog gen:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: gen snapshot [flags]")
	}
	switch args[0] {
	case "snapshot":
		fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
		source := fs.String("url", envOr("WATCHFOR_CATALOG_URL", catalog.SourceURL), "catalog endpoint")
		out := fs.String("out", filepath.Join(packageDir(), catalog.SnapshotFile), "snapshot file")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return writeSnapshot(*source, *out)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func writeSnapshot(source, out string) error {
	data, withSchemas, err := catalog.FetchLatest(context.Background(), source)
	if err != nil {
		return err
	}
	c, err := catalog.Parse(data)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	if !withSchemas || !c.HasSchemas() {
		// The typed monitor settings are generated from the per-field JSON
		// Schemas. An API that does not serve them yet can still refresh
		// everything else; the schemas are kept from the committed snapshot.
		fmt.Printf("NOTE: %s does not serve ?include=schema yet. Refreshing labels, descriptions, defaults, metrics and rules; keeping the JSON Schemas of the committed snapshot.\n", source)
		merged, missing := c.WithSchemasFrom(catalog.Get())
		if len(missing) > 0 {
			fmt.Printf("NOTE: %d config field(s) are new in the live catalog and have no schema yet: %v\n"+
				"      `make generate` will fail for them until the API serves ?include=schema or they get an entry in internal/monitortype/gen/overrides.go.\n", len(missing), missing)
		}
		c = merged
	}
	encoded, err := c.Marshal()
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, encoded, 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s: %d monitor types from %s\n", out, len(c.Types), source)
	return nil
}

// packageDir is internal/catalog, wherever the command is run from.
func packageDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "internal/catalog"
	}
	return filepath.Dir(filepath.Dir(file))
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
