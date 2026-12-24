package kernel_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"go.farcloser.world/blake3/v2/internal/kernel"
	"go.farcloser.world/blake3/v2/internal/refimpl"
)

// FuzzCompressBuffer: whatever the bytes and their count up to a SIMD group,
// at whatever counter and flags, CompressBuffer is the specification's tree
// over them. The deterministic walk pins every chunk count; this hands the
// engine the content and the odd lengths between.
func FuzzCompressBuffer(f *testing.F) {
	f.Add([]byte("seed"), uint64(0), uint32(0))
	f.Add(make([]byte, 5*kernel.ChunkSize+3), uint64(1<<32), uint32(kernel.FlagKeyedHash))

	f.Fuzz(func(t *testing.T, data []byte, counter uint64, flags uint32) {
		if len(data) > kernel.MaxSIMD*kernel.ChunkSize {
			data = data[:kernel.MaxSIMD*kernel.ChunkSize]
		}

		var buf [kernel.MaxSIMD * kernel.ChunkSize]byte
		copy(buf[:], data)

		flags &= kernel.FlagKeyedHash | kernel.FlagDeriveKeyContext | kernel.FlagDeriveKeyMaterial

		got := kernel.CompressBuffer(&buf, len(data), &testKey, counter, flags)
		want := refSubtree(data, testKey, counter, flags)

		if kernel.ChainingValue(got) != want.ChainingValue() {
			t.Fatalf(
				"%d bytes, counter %d, flags %d: CompressBuffer is not the specification's tree",
				len(data),
				counter,
				flags,
			)
		}
	})
}

// FuzzCompressBlocks: whatever the node and its counter, each of the
// MaxSIMD output blocks is the specification's compression at its own
// counter, and CompressBlocksN gives at least the blocks asked for, the
// same. The engine finds the counters at which a lane carries.
func FuzzCompressBlocks(f *testing.F) {
	f.Add([]byte("seed"), uint64(0), uint32(kernel.BlockSize), uint32(0), 1)
	f.Add(make([]byte, 96), uint64(1<<32-5), uint32(3), uint32(kernel.FlagRoot), 9)

	f.Fuzz(func(t *testing.T, data []byte, counter uint64, blockLen, flags uint32, numBlocks int) {
		var words [24]uint32

		for i := range min(len(words), len(data)/4) {
			words[i] = binary.LittleEndian.Uint32(data[4*i:])
		}

		node := kernel.Node{
			CV:       [8]uint32(words[:8]),
			Block:    [16]uint32(words[8:]),
			Counter:  counter,
			BlockLen: blockLen % (kernel.BlockSize + 1),
			Flags:    flags & 0x7f,
		}

		var want [kernel.MaxSIMD * kernel.BlockSize]byte

		for i := range kernel.MaxSIMD {
			out := refimpl.Compress(&node.CV, node.Block, counter+uint64(i), node.BlockLen, node.Flags)
			for j, w := range out {
				binary.LittleEndian.PutUint32(want[i*kernel.BlockSize+4*j:], w)
			}
		}

		var got [kernel.MaxSIMD * kernel.BlockSize]byte
		kernel.CompressBlocks(&got, node)

		if got != want {
			t.Fatalf("counter %d: CompressBlocks is not the specification's blocks", counter)
		}

		numBlocks = 1 + (numBlocks%kernel.MaxSIMD+kernel.MaxSIMD)%kernel.MaxSIMD

		var partial [kernel.MaxSIMD * kernel.BlockSize]byte

		n := kernel.CompressBlocksN(&partial, node, numBlocks)
		if n < numBlocks || n > kernel.MaxSIMD {
			t.Fatalf("counter %d: CompressBlocksN(%d) = %d", counter, numBlocks, n)
		}

		if !bytes.Equal(partial[:n*kernel.BlockSize], want[:n*kernel.BlockSize]) {
			t.Fatalf("counter %d: CompressBlocksN(%d)'s %d blocks are not the specification's", counter, numBlocks, n)
		}
	})
}
