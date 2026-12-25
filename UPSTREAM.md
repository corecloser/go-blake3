# Upstream

Fork of <https://github.com/lukechampine/blake3> (`master`).

- Forked from: [`dd9ffb9`](https://github.com/lukechampine/blake3/commit/dd9ffb94dc48974796a2c1aa2082d0c8cc284098), committed 2025-05-08
- Reviewed through: [`fecf4b2`](https://github.com/lukechampine/blake3/commit/fecf4b21fe11ddafe9b6329c659f251ba1d8093c), reviewed 2026-12-23

Every upstream commit after the fork point, through the reviewed one, is in
exactly one of the tables below. A port is a commit of this repository,
adapted to the fork; nothing is merged from upstream.

## Incorporated

| Upstream commit | Here | What |
| --- | --- | --- |
| [`12ee133`](https://github.com/lukechampine/blake3/commit/12ee133d445292357925cc91a0da114724c80b2d) | https://github.com/corecloser/go-blake3/issues/232 | The 4-way NEON kernels for chunks and parents on arm64, from a generator that writes the assembly text itself (`avo/arm64`), avo having no arm64 backend. Its 4-way kernel for output blocks is not here: `d3927d1` replaced it with the 8-way one. |
| [`dfbbf8b`](https://github.com/lukechampine/blake3/commit/dfbbf8bceade188239c9116a7d025b3ba6e88396) | https://github.com/corecloser/go-blake3/issues/237 | Its hash of a whole slice: up to a group in one call, and a longer one with no buffer held back and no copy of its last group. Its `guts.CompressSlice` is `kernel.CompressGroup` here, not exported, which copies a short group for the SIMD kernels where upstream's reads past the slice's length when its capacity allows. Not its `Hasher`: this fork's write path already holds a group back wherever a SIMD kernel is dispatched ("Changes upstream does not have"), nor its `guts.CompressBuffers`, whose work `kernel.CompressEigentree` does here. |
| [`8ffa00b`](https://github.com/lukechampine/blake3/commit/8ffa00b6aff8abadbba0655160e07e214744f809) | https://github.com/corecloser/go-blake3/issues/232 | The seven rounds as one subroutine the NEON kernels call, not a copy in each. |
| [`0f08b9b`](https://github.com/lukechampine/blake3/commit/0f08b9b5531f4e18303165a71caa8cbfd4c26645) | https://github.com/corecloser/go-blake3/issues/232 | Its arm64 part: the scalar routines for a single node and for the leading blocks of a chunk, which the one-node paths take on arm64; and a node compressed from its fields, `kernel.Compress` here, not exported, which `Sum512` takes for a block (https://github.com/corecloser/go-blake3/issues/237). Not its amd64 chunk-pair routine, `guts.PadBlock`, nor its change to `guts.CompressBuffers`, a function this fork does not have. |
| [`5306d8d`](https://github.com/lukechampine/blake3/commit/5306d8dcee663573169bbbbbeaade480781d8d37) | https://github.com/corecloser/go-blake3/issues/237 | The root of a whole slice is compressed from its node's fields. Not `guts.PadBlock`'s read of a whole block where it lies: a block is padded into a copy here. |
| [`d3927d1`](https://github.com/lukechampine/blake3/commit/d3927d1a7a5874030a5f522555154bd870e2c6f8) | https://github.com/corecloser/go-blake3/issues/232 | The 8-way NEON kernels for chunks, parents and output blocks. |
| [`d1036bd`](https://github.com/lukechampine/blake3/commit/d1036bd4ad876593103650ad326d149fd41ec29e) | https://github.com/corecloser/go-blake3/issues/233 | `bao.ExtractSlice` seeks past what lies before the slice when the reader its tree comes from can seek, and reads the last byte of each part it skips. Here nothing after the slice is read either way, an encoding whose header declares 2⁶² bytes or more is read through, and so is a reader from the seek it refuses, where upstream fails. |

## Not incorporated

| Upstream commit | Why |
| --- | --- |
| [`03215c7`](https://github.com/lukechampine/blake3/commit/03215c7e910fa60e8ff57596aa26974754293124) | A refactoring: one `CompressBuffer` over three kernels each platform provides. This fork keeps a dispatch file per architecture, which the arm64 port follows; what its new tests hold `CompressBuffer` and `CompressBlocks` to, a serial computation, `internal/kernel`'s bounded walks hold them to against the specification's reference. |
| [`bf18c99`](https://github.com/lukechampine/blake3/commit/bf18c997162e8d05b3afebc12c3b46a7849fe750) | Not ported: the pure-Go `G` still adds `b` before the message word. The NEON and scalar arm64 rounds ported here have upstream's order. |
| [`34e4871`](https://github.com/lukechampine/blake3/commit/34e4871f3c18cd2d0d530121f04a5f037c30bb81) | Not ported: amd64, the AVX2 routines' stack slots aligned to 32 bytes. |
| [`3db181c`](https://github.com/lukechampine/blake3/commit/3db181cebee5f5ad8181c312982af3cde9549907) | Not ported: amd64, an SSE4.1 routine for a single node. One node is compressed in Go on amd64 here. |
| [`37a0995`](https://github.com/lukechampine/blake3/commit/37a09958954a8976af3d88e605ca49e42859ede3) | Upstream's `Write` returns to scheduling by eigentrees, with `guts.CompressBuffers` and `guts.MergeEigentree`; this fork's `Write` never left them, and deals its trees out by its own measure (`ParallelGrain`, `ParallelFloor`). |
| [`093327e`](https://github.com/lukechampine/blake3/commit/093327e971ad078af9c96115df35a0ea9946e0a0) | Not ported: amd64, the AVX2 kernels loading messages by transposes in place of gathers. |
| [`6bccb60`](https://github.com/lukechampine/blake3/commit/6bccb60c9ccf32d1c5ab050f94601444ce905b3b) | Not ported: amd64, the AVX2 rounds' G functions interleaved. |
| [`5379acd`](https://github.com/lukechampine/blake3/commit/5379acd2c2b7b8a5e182d4568c382420a77d99fc) | Not ported: amd64, a cheaper AVX2 message load, and a prefetch. |
| [`9b52c00`](https://github.com/lukechampine/blake3/commit/9b52c0014d837bd3d9a6a6be40d4af3fbd740974) | Not ported: upstream compresses a write's last full group at once and holds its node back. This fork holds the group's bytes, which are also what its marshaled state carries. |
| [`adf142c`](https://github.com/lukechampine/blake3/commit/adf142c63f49e042be3d84cd8b4f26509e527709) | Upstream's README figures; this fork's README carries its own. |
| [`0a2f566`](https://github.com/lukechampine/blake3/commit/0a2f566716362b30ba951af397655fdee08afa3e) | An API change: `guts.Eigentrees` as an iterator. This fork's returns a slice, and `kernel.AppendEigentrees` fills a caller's array where no allocation is wanted. |
| [`b604633`](https://github.com/lukechampine/blake3/commit/b60463336e8d1be9947d05496eaf22b8aec42f23) | Not ported: amd64, the AVX-512 kernels rewritten around transposes, with routines for fewer than sixteen nodes. |
| [`730c961`](https://github.com/lukechampine/blake3/commit/730c961133b4a92cfce1e85625a2014c14885b8b) | Upstream's README figures. |
| [`331ff2d`](https://github.com/lukechampine/blake3/commit/331ff2d74e4357e8a963edf216fee4513d661d78) | An API removal: `guts.CompressEigentree`, `CompressChunk` and `BytesToWords`. This fork's `guts` keeps all three. |
| [`2869968`](https://github.com/lukechampine/blake3/commit/28699688acd5b3aa2a2c663d249d95b3e81f6e6c) | Not ported: large XOF reads dealt to workers in batches they claim. This fork splits a read evenly among goroutines from its own threshold. |
| [`997cbea`](https://github.com/lukechampine/blake3/commit/997cbea8b874e1073f2e73696bf15e4891932c0d) | Upstream's README figures. |
| [`85364d2`](https://github.com/lukechampine/blake3/commit/85364d2e140cf512d965d760913670ababdd1148) | Not ported: a tuning of `2869968`. |
| [`b2deac5`](https://github.com/lukechampine/blake3/commit/b2deac5d63afd765283710ed9edcf5515e7bf804) | Upstream's README figures. |
| [`fecf4b2`](https://github.com/lukechampine/blake3/commit/fecf4b21fe11ddafe9b6329c659f251ba1d8093c) | The merge of `d1036bd`: nothing of its own. |

## Changes upstream does not have

| Change | Here |
| --- | --- |
| `OutputReader.Seek` to an offset not aligned to the XOF's buffer no longer corrupts the next `Read`; `Seek` rejects offsets that would wrap | [`1a8774f`](https://github.com/corecloser/go-blake3/commit/1a8774f) |
| `New` panics on a negative size or a key of the wrong length; `bao` rejects `offset+length` overflow in `ExtractSlice`, `DecodeSlice` and `VerifyChunk`, verifies the root of an empty encoding, counts leaves exactly, and sizes the parent-merge stack for 2⁶⁴ bytes | [`fe4fe18`](https://github.com/corecloser/go-blake3/commit/fe4fe18) |
| Small and unaligned XOF reads compress only the blocks they need (`guts.CompressBlocksN`, a lazily filled `OutputReader`); `bao.Encode` reuses one parent buffer instead of allocating per node | [`eae253f`](https://github.com/corecloser/go-blake3/commit/eae253f) |
| The write path holds back what the dispatched path wants whole, a chunk in pure Go and a group of 16 on the SIMD kernels, so the kernels run full width; it schedules a write's trees by total size and parallelizes from one and a half parallel grains, 24 KiB in pure Go | [`96c0ae0`](https://github.com/corecloser/go-blake3/commit/96c0ae0), [`31e363f`](https://github.com/corecloser/go-blake3/commit/31e363f), https://github.com/corecloser/go-blake3/issues/157 |
| The amd64 kernels broadcast scalar arguments from registers and never read past `len(buf)` (upstream's assembly failed `go vet`'s asmdecl and read up to 16 KiB past the buffer) | https://github.com/corecloser/go-blake3/pull/8 |
| `bao.MaxGroup` bounds the chunk group; `group` and `dataLen` are checked at every entry point with a named panic | https://github.com/corecloser/go-blake3/pull/8 |
| The exported API is upstream's with `guts.CompressBlocksN` and `bao.MaxGroup` added and the five deprecated `Bao*` root wrappers removed | https://github.com/corecloser/go-blake3/pull/8 |
| A zero-length Bao slice carries the chunk at its start point, and `VerifyChunk` with no chunks is false rather than vacuously true; a header that cannot be read is an input cut short, `io.ErrUnexpectedEOF`, as is any encoding that ends early; `VerifyChunk` counts nodes in `uint64` | https://github.com/corecloser/go-blake3/pull/98 |
| `guts.CompressEigentree` refuses a partial chunk | https://github.com/corecloser/go-blake3/pull/99 |
| `bao.ErrSliceLength` is exported; a negative length panics in `Encode` as in `EncodedSize` (breaking) | https://github.com/corecloser/go-blake3/pull/103 |
| v2 (module path `/v2`, breaking): a constructor per mode (`New`, `NewKeyed`, `NewDeriveKey`), a 32-byte digest with longer output the XOF's, `Sum256Keyed` and `DeriveKey` returning its bytes, a hash state that marshals and restores on any host, `OutputReader.ReadAt`; `bao` as methods on an `Encoding` with `ErrVerification`; `guts` the tree primitives alone, the kernels and scheduling in `internal/kernel` | https://github.com/corecloser/go-blake3/pull/163 |
| The arm64 routines hold no value in R16 or R17 across their call to the rounds, registers a linker trampoline may use; declare their frames free of pointers, so that a fault under one becomes a panic and not a missing stack map; and are dispatched on `cpu.ARM64.HasASIMD`, so that `GODEBUG=cpu.asimd=off` runs the pure Go. `CompressEigentree` copies a short tree before the NEON kernels, which read whole lanes, can read past it | https://github.com/corecloser/go-blake3/issues/232 |
