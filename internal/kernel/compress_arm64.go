package kernel

import (
	"unsafe"
)

// scalarBlocks is the most output blocks CompressBlocksN compresses one at a
// time: from there up a NEON kernel's eight cost less.
const scalarBlocks = 2

// kernelsDispatched reports whether CompressBuffer and CompressBlocks take a
// NEON kernel on this host.
func kernelsDispatched() bool { return haveNEON }

// spread is ParallelGrain in groups and ParallelFloor in half groups, for
// the path this host takes.
func spread() (grain, floorHalves int) {
	if haveNEON {
		return 2, 24
	}

	return 1, 3
}

//go:noescape
func compressChunksNEON(cvs *[4][8]uint32, buf *[4 * ChunkSize]byte, key *[8]uint32, counter uint64, flags uint32)

//go:noescape
func compressParentsNEON(parents *[4][8]uint32, cvs *[8][8]uint32, key *[8]uint32, flags uint32)

//go:noescape
func compressChunks8NEON(cvs *[8][8]uint32, buf *[8 * ChunkSize]byte, key *[8]uint32, counter uint64, flags uint32)

//go:noescape
func compressParents8NEON(parents *[8][8]uint32, cvs *[16][8]uint32, key *[8]uint32, flags uint32)

//go:noescape
func compressBlocks8NEON(
	out *[8 * BlockSize]byte,
	block *[16]uint32,
	cv *[8]uint32,
	counter uint64,
	blockLen, flags uint32,
)

//go:noescape
func compressNodeARM64(out *[16]uint32, cv *[8]uint32, block *[16]uint32, counter uint64, blockLen, flags uint32)

// compressChunkBlocksARM64 compresses the n whole blocks at blocks, the first
// of which starts a chunk, replacing cv with the result. n is at least 1.
//
//go:noescape
func compressChunkBlocksARM64(cv *[8]uint32, blocks *byte, n, counter uint64, flags uint32)

// CompressNode compresses a node into a 16-word output.
func CompressNode(n Node) (out [16]uint32) {
	if !haveNEON {
		return compressNodeGeneric(n)
	}

	compressNodeARM64(&out, &n.CV, &n.Block, n.Counter, n.BlockLen, n.Flags)

	return out
}

// Compress is CompressNode for a node given by its fields, which it does
// not copy.
func Compress(out *[16]uint32, cv *[8]uint32, block *[16]uint32, counter uint64, blockLen, flags uint32) {
	if !haveNEON {
		*out = compressNodeGeneric(Node{CV: *cv, Block: *block, Counter: counter, BlockLen: blockLen, Flags: flags})

		return
	}

	compressNodeARM64(out, cv, block, counter, blockLen, flags)
}

// compressChunks stores the chaining values of the first n chunks of buf in
// cvs. The kernels take four chunks or eight, so they read buf, and write
// cvs, up to the next multiple of four past n; a lone last chunk is
// compressed alone, which costs less than a kernel.
func compressChunks(
	cvs *[MaxSIMD][8]uint32,
	buf *[MaxSIMD * ChunkSize]byte,
	n int,
	key *[8]uint32,
	counter uint64,
	flags uint32,
) {
	for i := 0; i < n; {
		at := counter + uint64(i) // #nosec G115 -- a chunk index, at most MaxSIMD

		switch left := n - i; {
		case left == 1:
			cvs[i] = ChainingValue(CompressChunk(buf[i*ChunkSize:][:ChunkSize], key, at, flags))

			return
		case left > 4:
			compressChunks8NEON((*[8][8]uint32)(cvs[i:]), (*[8 * ChunkSize]byte)(buf[i*ChunkSize:]), key, at, flags)

			i += 8
		default:
			compressChunksNEON((*[4][8]uint32)(cvs[i:]), (*[4 * ChunkSize]byte)(buf[i*ChunkSize:]), key, at, flags)

			i += 4
		}
	}
}

// CompressBuffer compresses the first buflen bytes of buf, up to MaxSIMD
// chunks, and returns their root node. buf must be a complete array the
// caller owns: the NEON kernels read it past buflen, to the end of their
// last four or eight chunks (the surplus only feeds lanes whose results are
// discarded), so a shorter slice reinterpreted as the array would be read
// past its length.
func CompressBuffer(buf *[MaxSIMD * ChunkSize]byte, buflen int, key *[8]uint32, counter uint64, flags uint32) Node {
	if buflen <= ChunkSize {
		return CompressChunk(buf[:buflen], key, counter, flags)
	}

	if !haveNEON {
		return compressBufferGeneric(buf[:buflen], key, counter, flags)
	}

	var cvs [MaxSIMD][8]uint32

	numChunks := uint64(buflen / ChunkSize) // #nosec G115 -- buflen is a buffer's length, never negative
	compressChunks(&cvs, buf, buflen/ChunkSize, key, counter, flags)

	if buflen%ChunkSize != 0 {
		// After the kernels: a partial chunk's lane is one they overwrite.
		partialChunk := buf[buflen-buflen%ChunkSize : buflen]
		cvs[numChunks] = ChainingValue(CompressChunk(partialChunk, key, counter+numChunks, flags))
		numChunks++
	}

	return mergeSubtrees(&cvs, numChunks, key, flags)
}

// CompressChunk compresses a single chunk, returning its final (uncompressed)
// node.
func CompressChunk(chunk []byte, key *[8]uint32, counter uint64, flags uint32) Node {
	n := Node{
		CV:       *key,
		Counter:  counter,
		BlockLen: BlockSize,
		Flags:    flags | FlagChunkStart,
	}

	// #nosec G103 -- the same bytes viewed as words; arm64 is little-endian
	blockBytes := (*[64]byte)(unsafe.Pointer(&n.Block))[:]

	if haveNEON {
		// Every block but the last, read where it lies.
		if whole := (len(chunk) - 1) / BlockSize; whole > 0 {
			compressChunkBlocksARM64(&n.CV, &chunk[0], uint64(whole), counter, flags)

			chunk = chunk[whole*BlockSize:]
			n.Flags &^= FlagChunkStart
		}
	} else {
		for len(chunk) > BlockSize {
			copy(blockBytes, chunk)
			chunk = chunk[BlockSize:]
			n.CV = ChainingValue(n)
			n.Flags &^= FlagChunkStart
		}
		// pad last block with zeros
		n.Block = [16]uint32{}
	}

	copy(blockBytes, chunk)
	n.BlockLen = uint32(len(chunk)) // #nosec G115 -- the last block, at most BlockSize bytes
	n.Flags |= FlagChunkEnd

	return n
}

// CompressBlocks compresses MaxSIMD copies of n with successive counter values,
// storing the results in out.
func CompressBlocks(out *[MaxSIMD * BlockSize]byte, n Node) {
	if !haveNEON {
		// #nosec G103 -- the same memory viewed as an array of the same size
		outs := (*[MaxSIMD][64]byte)(unsafe.Pointer(out))
		compressBlocksGeneric(outs, n)

		return
	}

	const half = MaxSIMD / 2

	compressBlocks8NEON(
		(*[half * BlockSize]byte)(out[:half*BlockSize]),
		&n.Block,
		&n.CV,
		n.Counter,
		n.BlockLen,
		n.Flags,
	)
	compressBlocks8NEON(
		(*[half * BlockSize]byte)(out[half*BlockSize:]),
		&n.Block,
		&n.CV,
		n.Counter+half,
		n.BlockLen,
		n.Flags,
	)
}

// CompressBlocksN compresses at least numBlocks copies of n with successive
// counter values, storing the results in out and returning the number of
// blocks computed, which may exceed numBlocks if doing so is cheap.
func CompressBlocksN(out *[MaxSIMD * BlockSize]byte, n Node, numBlocks int) int {
	if !haveNEON || numBlocks <= scalarBlocks {
		// #nosec G103 -- the same memory viewed as an array of the same size
		outs := (*[MaxSIMD][64]byte)(unsafe.Pointer(out))
		for i := range numBlocks {
			outs[i] = WordsToBytes(CompressNode(n))
			n.Counter++
		}

		return numBlocks
	}

	const half = MaxSIMD / 2

	compressBlocks8NEON(
		(*[half * BlockSize]byte)(out[:half*BlockSize]),
		&n.Block,
		&n.CV,
		n.Counter,
		n.BlockLen,
		n.Flags,
	)

	if numBlocks <= half {
		return half
	}

	compressBlocks8NEON(
		(*[half * BlockSize]byte)(out[half*BlockSize:]),
		&n.Block,
		&n.CV,
		n.Counter+half,
		n.BlockLen,
		n.Flags,
	)

	return MaxSIMD
}

// mergeSubtrees merges the first numCVs chaining values in cvs into a single
// parent node. It overwrites cvs in place as it goes.
func mergeSubtrees(cvs *[MaxSIMD][8]uint32, numCVs uint64, key *[8]uint32, flags uint32) Node {
	if !haveNEON {
		return mergeSubtreesGeneric(cvs, numCVs, key, flags)
	}

	for numCVs > 2 {
		// An odd chaining value is carried up a level, to a slot the
		// kernels may have written a discarded lane to.
		last := cvs[numCVs-1]

		// The kernels store their parents over the children they read, in
		// the same array: each has every child on its stack before it
		// stores one.
		switch pairs := numCVs / 2; {
		case pairs > 4:
			compressParents8NEON((*[8][8]uint32)(cvs[:8]), cvs, key, flags)
		case pairs > 1:
			compressParentsNEON((*[4][8]uint32)(cvs[:4]), (*[8][8]uint32)(cvs[:8]), key, flags)
		default:
			cvs[0] = ChainingValue(ParentNode(cvs[0], cvs[1], key, flags))
		}

		if numCVs%2 != 0 {
			cvs[numCVs/2] = last
		}

		numCVs = (numCVs + 1) / 2
	}

	return ParentNode(cvs[0], cvs[1], key, flags)
}

// BytesToWords converts an array of 64 bytes to an array of 16 words.
func BytesToWords(bytes [64]byte) [16]uint32 {
	// #nosec G103 -- the same bytes viewed as words; arm64 is little-endian
	return *(*[16]uint32)(unsafe.Pointer(&bytes))
}

// WordsToBytes converts an array of 16 words to an array of 64 bytes.
func WordsToBytes(words [16]uint32) [64]byte {
	return *(*[64]byte)(unsafe.Pointer(&words)) // #nosec G103 -- the same bytes viewed as words; arm64 is little-endian
}
