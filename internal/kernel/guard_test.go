//go:build linux || darwin

package kernel_test

// The guard walk: every function that reads a caller's bytes, or writes
// them, is handed memory that ends where an inaccessible page begins. A read
// or a write one byte past the end faults, which no comparison of results
// can show: a kernel that reads too far computes the right answer from
// lanes it discards.

import (
	"bytes"
	"os"
	"runtime/debug"
	"slices"
	"syscall"
	"testing"

	"go.farcloser.world/blake3/v2/internal/kernel"
	"go.farcloser.world/blake3/v2/internal/refimpl"
)

// guarded returns n bytes of test data that end at inaccessible memory. The
// slice's capacity runs on over that memory for a SIMD group and more: what
// a function could reinterpret as a whole buffer, and must not read.
func guarded(t *testing.T, n int) []byte {
	t.Helper()

	page := os.Getpagesize()
	roundUp := func(size int) int { return (size + page - 1) / page * page }
	data, guard := roundUp(n), roundUp(kernel.MaxSIMD*kernel.ChunkSize)

	mem, err := syscall.Mmap(
		-1,
		0,
		data+guard,
		syscall.PROT_READ|syscall.PROT_WRITE,
		syscall.MAP_ANON|syscall.MAP_PRIVATE,
	)
	if err != nil {
		t.Fatalf("mmap: %v", err)
	}

	t.Cleanup(func() {
		if err := syscall.Munmap(mem); err != nil {
			t.Errorf("munmap: %v", err)
		}
	})

	copy(mem[data-n:data], testData(n))

	if err := syscall.Mprotect(mem[data:], syscall.PROT_NONE); err != nil {
		t.Fatalf("mprotect: %v", err)
	}

	return mem[data-n : data]
}

// unfaulted runs f, and fails the test when it touches inaccessible memory
// on this goroutine. A fault on another goroutine ends the process, which
// fails the test as surely.
func unfaulted(t *testing.T, what string, f func()) {
	t.Helper()

	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: %v", what, r)
		}
	}()

	f()
}

// TestGuardCompressChunk: a chunk of every length is read to its last byte
// and no further.
func TestGuardCompressChunk(t *testing.T) {
	t.Parallel()

	mem := guarded(t, kernel.ChunkSize)

	for n := range kernel.ChunkSize + 1 {
		chunk := mem[len(mem)-n:]

		unfaulted(t, "CompressChunk", func() {
			node := kernel.CompressChunk(chunk, &testKey, 3, kernel.FlagKeyedHash)

			state := refimpl.ChunkState{Cv: testKey, Counter: 3, Flags: kernel.FlagKeyedHash}
			state.Update(chunk)

			if kernel.ChainingValue(node) != state.Output().ChainingValue() {
				t.Fatalf("len %d: the chunk's output is not the specification's", n)
			}
		})
	}
}

// TestGuardCompressBuffer: whatever buflen is, the buffer is read no further
// than its own end.
func TestGuardCompressBuffer(t *testing.T) {
	t.Parallel()

	buf := (*[kernel.MaxSIMD * kernel.ChunkSize]byte)(guarded(t, kernel.MaxSIMD*kernel.ChunkSize))

	for chunks := range kernel.MaxSIMD + 1 {
		for _, extra := range []int{-1, 0, 1, kernel.BlockSize, kernel.ChunkSize - 1} {
			n := chunks*kernel.ChunkSize + extra
			if n < 0 || n > len(buf) {
				continue
			}

			unfaulted(t, "CompressBuffer", func() {
				got := kernel.CompressBuffer(buf, n, &testKey, 5, 0)

				if kernel.ChainingValue(got) != refSubtree(buf[:n], testKey, 5, 0).ChainingValue() {
					t.Fatalf("%d bytes: CompressBuffer is not the specification's tree", n)
				}
			})
		}
	}
}

// TestGuardCompressEigentree: a tree is read to len(buf) and no further,
// whether its capacity ends there or runs on for a whole SIMD group, which
// the kernels must then not take for a buffer of theirs; a tree of several
// groups, which goroutines share, as one of a single kernel call.
func TestGuardCompressEigentree(t *testing.T) {
	t.Parallel()

	const most = 64 // chunks: four groups, past ParallelFloor on every path but AVX2's

	mem := guarded(t, most*kernel.ChunkSize)

	for chunks := 1; chunks <= most; chunks *= 2 {
		tree := mem[len(mem)-chunks*kernel.ChunkSize:]
		want := refSubtree(tree, testKey, 2*most, 0).ChainingValue()

		for _, in := range [][]byte{tree, slices.Clip(tree)} {
			unfaulted(t, "CompressEigentree", func() {
				if kernel.ChainingValue(kernel.CompressEigentree(in, &testKey, 2*most, 0)) != want {
					t.Fatalf("%d chunks (cap %d): CompressEigentree is not the specification's tree", chunks, cap(in))
				}
			})

			unfaulted(t, "SpreadEigentree", func() {
				if kernel.ChainingValue(kernel.SpreadEigentree(in, &testKey, 2*most, 0)) != want {
					t.Fatalf("%d chunks (cap %d): SpreadEigentree is not the specification's tree", chunks, cap(in))
				}
			})
		}
	}
}

// TestGuardCompressBlocks: the output blocks are written to the end of out
// and no further, however many are asked for.
func TestGuardCompressBlocks(t *testing.T) {
	t.Parallel()

	out := (*[kernel.MaxSIMD * kernel.BlockSize]byte)(guarded(t, kernel.MaxSIMD*kernel.BlockSize))

	node := kernel.CompressChunk(testData(100), &kernel.IV, 0, 0)
	node.Flags |= kernel.FlagRoot

	ref := refimpl.ChunkState{Cv: refimpl.IV}
	ref.Update(testData(100))

	want := ref.Output().RootBytes(0, len(out))

	unfaulted(t, "CompressBlocks", func() {
		kernel.CompressBlocks(out, node)

		if !bytes.Equal(out[:], want) {
			t.Fatal("CompressBlocks is not the stream")
		}
	})

	for numBlocks := 1; numBlocks <= kernel.MaxSIMD; numBlocks++ {
		unfaulted(t, "CompressBlocksN", func() {
			got := kernel.CompressBlocksN(out, node, numBlocks)

			if got < numBlocks || !bytes.Equal(out[:got*kernel.BlockSize], want[:got*kernel.BlockSize]) {
				t.Fatalf("CompressBlocksN(%d)'s %d blocks are not the stream", numBlocks, got)
			}
		})
	}
}
