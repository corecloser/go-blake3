package kernel_test

// The differential: what this process computes on the arm it dispatches,
// against what a child process computes with every assembly routine off. The
// two arms are one binary and a process apart, since the arm is fixed when
// the process starts; the child is this test binary, run again with
// GODEBUG=cpu.asimd=off and required to have taken the pure-Go arm.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.farcloser.world/blake3/v2/internal/kernel"
)

// transcriptEnv names the file a child writes its transcript to; set, the
// process is the child.
const transcriptEnv = "BLAKE3_DIFFERENTIAL_TRANSCRIPT"

// entry is one result in a transcript, under the name of what produced it.
type entry struct {
	name string
	out  []byte
}

func nodeBytes(n kernel.Node) []byte {
	out, err := binary.Append(nil, binary.LittleEndian, n)
	if err != nil {
		panic(err)
	}

	return out
}

// boundaryLengths are the buffer lengths the transcript walks: every length
// to two chunks and a block, then one step either side of every block
// boundary to a SIMD group, which takes in every chunk boundary and the
// kernels' widths of four, eight and sixteen chunks.
func boundaryLengths() []int {
	var lengths []int

	for n := range kernel.MaxSIMD*kernel.ChunkSize + 1 {
		if r := n % kernel.BlockSize; n <= 2*kernel.ChunkSize+kernel.BlockSize || r <= 1 || r == kernel.BlockSize-1 {
			lengths = append(lengths, n)
		}
	}

	return lengths
}

// wrapCounters are counters at which a run of n nodes carries from the low
// word into the high one in each of its lanes in turn, with the plain ones.
func wrapCounters(n uint64) []uint64 {
	counters := []uint64{0, 1, math.MaxUint64 - n}

	for back := uint64(1); back <= n; back++ {
		counters = append(counters, 1<<32-back)
	}

	return counters
}

// transcript is every kernel entry point's result on fixed inputs.
func transcript() []entry {
	var entries []entry

	add := func(out []byte, format string, args ...any) {
		entries = append(entries, entry{fmt.Sprintf(format, args...), out})
	}

	rng := rand.New(rand.NewPCG(7, 7))

	for i := range 400 {
		var n kernel.Node

		for j := range n.CV {
			n.CV[j] = rng.Uint32()
		}

		for j := range n.Block {
			n.Block[j] = rng.Uint32()
		}

		n.Counter = []uint64{rng.Uint64(), uint64(rng.Uint32()), math.MaxUint32, math.MaxUint64}[i%4]
		n.BlockLen = uint32(rng.IntN(kernel.BlockSize + 1))
		n.Flags = rng.Uint32() & 0x7f

		words := kernel.CompressNode(n)
		block := kernel.WordsToBytes(words)
		add(block[:], "CompressNode %d", i)

		var out [kernel.MaxSIMD * kernel.BlockSize]byte

		for _, counter := range wrapCounters(kernel.MaxSIMD) {
			n.Counter = counter
			kernel.CompressBlocks(&out, n)
			add(bytes.Clone(out[:]), "CompressBlocks %d at %d", i, counter)

			// Only the blocks asked for: how many more are computed is the
			// arm's own.
			numBlocks := 1 + i%kernel.MaxSIMD
			kernel.CompressBlocksN(&out, n, numBlocks)
			add(bytes.Clone(out[:numBlocks*kernel.BlockSize]), "CompressBlocksN %d at %d", i, counter)
		}
	}

	var buf [kernel.MaxSIMD * kernel.ChunkSize]byte
	copy(buf[:], testData(len(buf)))

	for n := range kernel.ChunkSize + 1 {
		for _, counter := range []uint64{0, math.MaxUint32, math.MaxUint64} {
			add(
				nodeBytes(kernel.CompressChunk(buf[:n], &testKey, counter, kernel.FlagKeyedHash)),
				"CompressChunk %d at %d", n, counter,
			)
		}
	}

	for _, n := range boundaryLengths() {
		add(nodeBytes(kernel.CompressBuffer(&buf, n, &testKey, 0, 0)), "CompressBuffer %d", n)
	}

	for chunks := range kernel.MaxSIMD + 1 {
		for _, extra := range []int{0, 1} {
			n := chunks*kernel.ChunkSize + extra
			if n > len(buf) {
				continue
			}

			for _, counter := range wrapCounters(kernel.MaxSIMD) {
				add(
					nodeBytes(kernel.CompressBuffer(&buf, n, &testKey, counter, kernel.FlagDeriveKeyMaterial)),
					"CompressBuffer %d at %d", n, counter,
				)
			}
		}
	}

	// To 256 chunks: sixteen groups, past every path's ParallelFloor, so
	// that the groups are dealt out and their chaining values merged a
	// kernel's width at a time.
	tree := testData(256 * kernel.ChunkSize)

	for chunks := 1; chunks <= 256; chunks *= 2 {
		for _, counter := range []uint64{0, 1<<32 - uint64(chunks), 1 << 32} {
			add(
				nodeBytes(kernel.CompressEigentree(tree[:chunks*kernel.ChunkSize], &testKey, counter, 0)),
				"CompressEigentree %d at %d", chunks, counter,
			)
		}
	}

	return entries
}

func writeTranscript(path string, entries []entry) error {
	var file bytes.Buffer

	for _, e := range entries {
		fmt.Fprintf(&file, "%s: %x\n", e.name, e.out)
	}

	return os.WriteFile(path, file.Bytes(), 0o600)
}

// TestDifferentialGeneric: every kernel entry point gives, on the arm this
// process dispatches, what the pure-Go arm gives.
func TestDifferentialGeneric(t *testing.T) {
	t.Parallel()

	if path := os.Getenv(transcriptEnv); path != "" {
		if err := writeTranscript(path, transcript()); err != nil {
			t.Fatal(err)
		}

		return
	}

	if kernel.Width() == 1 {
		t.Skip("this process is the pure-Go arm: there is no other to hold it to")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "transcript")

	debug := "cpu.asimd=off"
	if set := os.Getenv("GODEBUG"); set != "" {
		debug = set + "," + debug
	}

	child := exec.CommandContext(t.Context(), exe, "-test.run=^(TestRequiredISA|TestDifferentialGeneric)$", "-test.v")

	child.Env = append(os.Environ(), "GODEBUG="+debug, "BLAKE3_REQUIRE_ISA=generic", transcriptEnv+"="+path)

	out, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("the pure-Go child: %v\n%s", err, out)
	}

	// A pass is the pure-Go arm's only if the child proved it took it.
	if !bytes.Contains(out, []byte("--- PASS: TestRequiredISA")) {
		t.Fatalf("the child did not prove it ran the pure-Go arm:\n%s", out)
	}

	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	generic := strings.Split(strings.TrimSuffix(string(file), "\n"), "\n")
	here := transcript()

	if len(generic) != len(here) {
		t.Fatalf("the pure-Go arm's transcript has %d entries, this arm's %d", len(generic), len(here))
	}

	for i, e := range here {
		if line := fmt.Sprintf("%s: %x", e.name, e.out); line != generic[i] {
			t.Fatalf("%s differs from the pure-Go arm:\n  here: %x\n  pure Go: %s", e.name, e.out, generic[i])
		}
	}
}
