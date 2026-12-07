// Command terraform-provider-watchfor is the Terraform provider for
// WatchFor (https://watchfor.io).
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"runtime/debug"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/provider"
)

// version is set by GoReleaser at build time.
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers such as delve")
	flag.Parse()
	quietSDKLogs()
	tuneGC()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/watchfor-io/watchfor",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}

// quietSDKLogs switches the plugin SDK's own logging off when nobody asked
// for logs.
//
// Without any TF_LOG* variable Terraform throws provider logs away, but the
// framework still writes a TRACE line for every step of every RPC, encoded as
// JSON and sent over the plugin's stderr. In a plan of thousands of monitors
// that was most of the provider's time. When any TF_LOG* variable is set,
// nothing changes: the SDK logs as configured.
func quietSDKLogs() {
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TF_LOG") {
			return
		}
	}
	for _, k := range []string{"TF_LOG_SDK", "TF_LOG_SDK_FRAMEWORK", "TF_LOG_SDK_PROTO"} {
		_ = os.Setenv(k, "OFF")
	}
}

// defaultGCPercent is the garbage collector's target when GOGC is not set:
// the heap may grow to 1.5 times what is live, not twice (Go's default 100).
//
// A plan of many monitors allocates a lot of short-lived memory in the
// plugin framework and the protocol library, far more than stays live. With
// Go's default the provider's peak memory is noticeably higher than at 50,
// at the same wall time (TestScaleWithStub measures it). GOGC set in the
// environment wins, so a very large state can go lower (GOGC=25: less memory,
// a little slower), or higher to trade memory for CPU.
const defaultGCPercent = 50

func tuneGC() {
	if _, set := os.LookupEnv("GOGC"); set {
		return
	}
	debug.SetGCPercent(defaultGCPercent)
}
