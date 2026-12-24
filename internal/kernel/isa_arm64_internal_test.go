//go:build arm64

package kernel

import (
	"os"
	"testing"
)

// TestRequiredISA fails when BLAKE3_REQUIRE_ISA names a dispatch arm this
// process does not take: neon, or generic (every assembly routine off, the
// pure-Go code). The ISA lanes set it: the other tests then prove that arm,
// not whichever the host happened to select, produced the specification's
// results. Unset, the test is skipped.
func TestRequiredISA(t *testing.T) {
	t.Parallel()

	switch isa := os.Getenv("BLAKE3_REQUIRE_ISA"); isa {
	case "":
		t.Skip("BLAKE3_REQUIRE_ISA is not set")
	case "neon":
		if !haveNEON {
			t.Fatal("BLAKE3_REQUIRE_ISA=neon: this process does not dispatch the NEON kernels")
		}
	case "generic":
		if haveNEON {
			t.Fatal("BLAKE3_REQUIRE_ISA=generic: this process dispatches the NEON kernels; GODEBUG turns them off")
		}
	default:
		t.Fatalf("BLAKE3_REQUIRE_ISA=%q: the arms are neon and generic", isa)
	}
}
