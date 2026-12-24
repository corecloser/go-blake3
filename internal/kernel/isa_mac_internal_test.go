package kernel

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// TestAMacTakesTheKernels: every arm64 Mac has Advanced SIMD, so a process
// there dispatches the NEON kernels unless GODEBUG turned them off. No CI
// job requires that arm by name on macOS: without this, a build that lost
// the kernels there would pass the whole suite on the pure Go. The file
// has no build constraint, so that one gone wrong cannot take it too.
func TestAMacTakesTheKernels(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("this host is not an arm64 Mac")
	}

	if debug := os.Getenv(
		"GODEBUG",
	); strings.Contains(debug, "cpu.asimd=off") ||
		strings.Contains(debug, "cpu.all=off") {
		t.Skip("GODEBUG turns the kernels off")
	}

	if !kernelsDispatched() {
		t.Fatal("this process does not dispatch the NEON kernels, and GODEBUG did not turn them off")
	}
}
