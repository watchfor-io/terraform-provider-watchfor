package main

import (
	"os"
	"runtime/debug"
	"strings"
	"testing"
)

func TestQuietSDKLogs(t *testing.T) {
	sdk := []string{"TF_LOG_SDK", "TF_LOG_SDK_FRAMEWORK", "TF_LOG_SDK_PROTO"}
	unsetAll := func() {
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "TF_LOG") {
				k, _, _ := strings.Cut(kv, "=")
				t.Setenv(k, "") // restored after the test
				_ = os.Unsetenv(k)
			}
		}
	}

	// Nobody asked for logs: the SDK's own logging is off.
	unsetAll()
	quietSDKLogs()
	for _, k := range sdk {
		if got := os.Getenv(k); got != "OFF" {
			t.Errorf("%s = %q with no TF_LOG* set, want OFF", k, got)
		}
	}

	// Someone asked for logs: nothing is changed.
	unsetAll()
	t.Setenv("TF_LOG", "DEBUG")
	quietSDKLogs()
	for _, k := range sdk {
		if got, set := os.LookupEnv(k); set {
			t.Errorf("%s = %q with TF_LOG=DEBUG, want it left unset", k, got)
		}
	}
}

func TestTuneGC(t *testing.T) {
	restore := debug.SetGCPercent(100)
	t.Cleanup(func() { debug.SetGCPercent(restore) })

	if old, set := os.LookupEnv("GOGC"); set {
		t.Cleanup(func() { _ = os.Setenv("GOGC", old) })
	}
	_ = os.Unsetenv("GOGC")
	tuneGC()
	if got := debug.SetGCPercent(100); got != defaultGCPercent {
		t.Errorf("without GOGC the GC percent is %d, want %d", got, defaultGCPercent)
	}

	t.Setenv("GOGC", "200")
	debug.SetGCPercent(200) // what the runtime read from GOGC at start
	tuneGC()
	if got := debug.SetGCPercent(100); got != 200 {
		t.Errorf("with GOGC=200 the GC percent is %d, want it left at 200", got)
	}
}
