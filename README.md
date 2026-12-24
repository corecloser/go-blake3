# blake3

[BLAKE3](https://github.com/BLAKE3-team/BLAKE3) for Go: hashing, keyed
hashing, key derivation, extendable output, and
[Bao](https://github.com/oconnor663/bao) verified streaming, with AVX-512 and
AVX2 kernels on amd64, NEON kernels on arm64, and pure Go everywhere else.

This module began as a fork of
[lukechampine/blake3](https://github.com/lukechampine/blake3)
(`lukechampine.com/blake3`). What was taken from upstream, what was changed,
and where the two have since parted is recorded in
[UPSTREAM.md](./UPSTREAM.md); from v2 the API is this module's own.

## Install

```
go get go.farcloser.world/blake3/v2
```

Go 1.27 or later. The one dependency is `golang.org/x/sys`, for CPU feature
detection on amd64 and arm64.

## Packages

| Package | What it is |
| --- | --- |
| `blake3` | A `hash.Hash` in each of BLAKE3's three modes, the one-shots, a seekable random-access extendable output, and a hash state that marshals and restores on any host. |
| `bao` | Bao verified streaming: encodings that carry the hash tree beside the data, or apart from it, so any prefix or slice verifies against the root alone. |
| `guts` | The tree-hashing primitives the two packages above are built from, for callers that hash their own trees. |

## Hashing

A `Hasher` is a [`hash.Hash`](https://pkg.go.dev/hash#Hash) with a 32-byte
digest. `New` is the plain hash, `NewKeyed` the keyed mode under a 32-byte
key (a MAC), `NewDeriveKey` the key-derivation mode under a context string.

```go
h := blake3.New()
if _, err := io.Copy(h, r); err != nil {
	return err
}
digest := h.Sum(nil) // 32 bytes

sum := blake3.Sum256(data)           // the same, in one call
wide := blake3.Sum512(data)          // the first 64 bytes of the output
mac := blake3.Sum256Keyed(key, data) // key is a [32]byte
```

Key derivation takes a context string that should be hardcoded, globally
unique and application-specific, so that no two applications derive the same
key from the same material; a good form is `[application] [commit timestamp]
[purpose]`. The derived key may be any length.

```go
const ctx = "example.com 2026-11-12 session tokens v1"

sub := blake3.DeriveKey(ctx, master, 64) // 64 bytes

d := blake3.NewDeriveKey(ctx) // the same, streaming the material
d.Write(master)
sub = d.Sum(nil) // 32 bytes; more through d.XOF()
```

A `Hasher` holds no pointers, so copying one forks its state: the copy and
the original continue independently. `Write` never fails, and `Sum` leaves the
state alone, so it may be called at any point and as often as wanted. A
`Hasher` is not safe for concurrent use.

## Extendable output

`Hasher.XOF` returns an `OutputReader` over the 2^64 - 1 bytes of output of
everything written so far: an `io.ReadSeeker`, and an `io.ReaderAt` whose
`ReadAt` leaves the position alone and may run from several goroutines at
once. The first 32 bytes are the digest.

```go
xof := h.XOF()

buf := make([]byte, 1<<20)
if _, err := xof.ReadAt(buf, 1<<30); err != nil { // one MiB, a GiB in
	return err
}
```

## Keeping a hash in progress

A `Hasher` implements `encoding.BinaryMarshaler`, `BinaryUnmarshaler` and
`BinaryAppender`. The state is 50 bytes for a hash of nothing, 32 more for
each subtree in progress, and the input held back: at most 18 KiB in all. It
names nothing about the host that wrote it: a state marshaled on one machine
restores on any other, whatever kernels each has, and continues from where it
was. Hosts hold back different amounts, so two hosts' states of the same
input need not be the same bytes. The state carries the key, so it is as secret
as the key: not to be stored or sent where the key would not be.

The state starts with a tag and a format version. `UnmarshalBinary` restores
the version this release writes and refuses any other: a state from a release
with another version is an error, never a different state.

```go
state, err := h.MarshalBinary()
if err != nil {
	return err
}

var again blake3.Hasher
if err := again.UnmarshalBinary(state); err != nil { // not a state MarshalBinary made
	return err
}
again.Write(rest)
```

## Verified streaming

Package `bao` implements the [Bao format](https://github.com/oconnor663/bao):
the BLAKE3 tree written beside the data (combined) or apart from it
(outboard), so that a reader verifies the content against the 32-byte root
as it streams, and a slice of the content comes with the nodes that prove it.
An `Encoding` value names the format, its zero value standard Bao; every
operation is a method on it. Content that does not verify is
`bao.ErrVerification`, and a decoder writes nothing it has not verified.

```go
enc := bao.Encoding{} // {Outboard: true} keeps the tree apart from the data

// Encode: dst is an io.WriterAt with room for enc.EncodedSize(size) bytes;
// root is the BLAKE3 hash of the data.
root, err := enc.Encode(dst, src, size)
if err != nil {
	return err
}

// Decode streams the verified content to w; the third argument is the
// outboard tree, nil for a combined encoding.
if err := enc.Decode(w, encoded, nil, root); err != nil {
	return err // bao.ErrVerification, or the reader's or writer's own
}

// A slice: the content from offset for length bytes, and the nodes that
// prove it, which anyone verifies with the root alone.
if err := enc.ExtractSlice(sliceW, encoded, nil, offset, length); err != nil {
	return err
}
if err := enc.DecodeSlice(w, slice, offset, length, root); err != nil {
	return err
}

// In memory.
combined, root := enc.EncodeBuf(data)
if err := enc.VerifyBuf(combined, nil, root); err != nil {
	return err
}
content, err := enc.VerifySlice(slice, offset, length, root)
if err != nil {
	return err
}
```

`Encoding.Group` sets the chunk-group size as a power of two, `1024 << Group`
bytes a leaf; `0` is standard Bao, and larger groups trade finer slices for a
smaller tree and the SIMD kernels' full width.

## Building your own trees

Package `guts` is the compression function, chunk and parent nodes, and the
eigentree helpers, for a format that lays BLAKE3's tree out its own way.
Everything it computes is fixed by the specification.

```go
left := guts.ChainingValue(guts.CompressChunk(chunk0, &guts.IV, 0, 0))
right := guts.ChainingValue(guts.CompressChunk(chunk1, &guts.IV, 1, 0))
root := guts.ParentNode(left, right, &guts.IV, guts.FlagRoot)
out := guts.CompressNode(root) // the first eight words are the digest
```

A root that is not a parent, the node `CompressChunk`, `CompressBuffer` or
`CompressEigentree` returns, is made by setting `guts.FlagRoot` in its
`Flags`, not by passing the flag in.

## Performance

On amd64 the AVX-512 and AVX2 kernels are selected at runtime from the CPU's
features. `Write` holds a group of sixteen chunks back and hands the kernels
whole groups, so a write costs one kernel call per 16 KiB; from 192 KiB
under AVX-512 and 256 KiB under AVX2 a write's trees go to goroutines, as do
large output reads. Medians of six runs of `just bench-amd64` on 2026-11-22
([run 45000959243](https://github.com/corecloser/go-blake3/actions/runs/45000959243)),
a GitHub `ubuntu-24.04` runner with an Intel Xeon 6975P-C (4 vCPUs), Go
1.27.4; the AVX-512 kernels as dispatched, then the same binary with
`GODEBUG=cpu.avx512f=off` (AVX2) and with `cpu.avx2=off` as well (pure Go).
Half the range over the median is under 3.6% everywhere.

| Benchmark | AVX-512 | AVX2 | pure Go |
| --- | ---: | ---: | ---: |
| `Write`, io.Copy's 32 KiB, per KiB | 204 ns | 312 ns | 1.28 µs |
| `WriteSizes/4096` | 810 ns | 1.24 µs | 6.42 µs |
| `WriteSizes/32768` | 6.46 µs | 9.88 µs | 41.42 µs |
| `WriteSizes/131072` | 25.41 µs | 39.26 µs | 111.3 µs |
| `WriteSizes/1048576` | 121.8 µs | 175.2 µs | 655.8 µs |
| `XOF/65536` | 25.17 µs | 22.87 µs | 59.65 µs |
| `XOF/1048576` | 144.1 µs | 157.0 µs | 558.8 µs |
| `Sum256/64` | 100 ns | 100 ns | 100 ns |
| `Sum256/1024` | 1.47 µs | 1.47 µs | 1.47 µs |
| `Sum256/1048576` | 124.9 µs | 176.3 µs | 658.7 µs |

In throughput, hashing 1 MiB runs at 8.6 GB/s under AVX-512, 6.0 under AVX2
and 1.6 in pure Go, and io.Copy's 32 KiB writes at 5.1, 3.3 and 0.79; XOF
output at 1 MiB runs at 7.3, 6.7 and 1.9, the two SIMD paths near equal there.
Inputs of a chunk or less never reach the kernels and cost the same on every
path. A `Write` of up to 24 KiB allocates nothing on any path, nor one of up
to 32 KiB, io.Copy's size, under the SIMD kernels; in pure Go io.Copy's
writes are dealt out to goroutines, and allocate.

On arm64 the NEON kernels are dispatched on every host. A kernel takes eight
chunks, or four; a lone chunk and a single block go to scalar assembly; and a
write's trees go to goroutines from 192 KiB. Medians of 6 rounds of
`just bench-arm64` on 2026-12-24, an Apple M5 Pro (6 super and 12
performance cores), Go 1.27.5: the NEON kernels as dispatched and the same
binary with `GODEBUG=cpu.asimd=off` (pure Go), in alternating rounds, on a
machine doing little else: its load average was 2 to 7 over the run, and no
figure's range is wider than an eighth of its median.

| Benchmark | NEON | pure Go |
| --- | ---: | ---: |
| `Write`, io.Copy's 32 KiB, per KiB | 266 ns | 829 ns |
| `WriteSizes/4096` | 1.08 µs | 5.04 µs |
| `WriteSizes/32768` | 8.50 µs | 26.53 µs |
| `WriteSizes/131072` | 33.92 µs | 54.34 µs |
| `WriteSizes/1048576` | 74.00 µs | 231.5 µs |
| `XOF/65536` | 16.47 µs | 33.09 µs |
| `XOF/1048576` | 71.58 µs | 191.0 µs |
| `Sum256/64` | 61 ns | 69 ns |
| `Sum256/1024` | 717 ns | 1.07 µs |
| `Sum256/1048576` | 82.89 µs | 233.1 µs |

By the median of the rounds' own ratios, the NEON kernels are 4.4 to 4.7
times as fast as the pure Go on one core (writes of 4 to 24 KiB). Past
that the pure Go is dealt out to goroutines and the NEON kernels, until 192
KiB, are not: 3.1 times at io.Copy's 32 KiB, 2.3 at 64 KiB, 1.6 at 128 KiB;
and 3.1 times at 1 MiB, with both spread over the cores. XOF output is 2.0
times as fast at 64 KiB and 2.7 at 1 MiB; a 64-byte input 1.1 times and a
chunk 1.5, on the scalar assembly. In throughput the medians are 3.8 GB/s
on one core against 0.8, and 14.2 against 4.5 hashing 1 MiB.

`just bench` runs the benchmarks on the host; `just bench-amd64` runs the
three paths on a linux/amd64 host with AVX-512, and the `bench` workflow does
the same on a runner when one with `avx512f` is drawn; `just bench-arm64`
runs the two paths on any arm64 host. A cloud runner is one machine on one
day; the artifact of a run is its raw output.

## Correctness

Every path is held to two independent statements of the algorithm: the
BLAKE3 team's published test vectors, at the lengths they cover, and a port
of the specification's reference implementation
(`internal/refimpl`), at every length and output offset the bounded walks
visit; Bao is held to its reference encoder, the Bao golden files and abao's
chunk-group vectors. Six fuzz targets drive the kernels, the write scheduler,
the restoring of a marshaled state and the Bao decoders, and the race detector
runs the suite. On arm64 the NEON kernels' results are also compared with the
pure Go's, computed by the same test binary in a second process, at every
chunk length and around every block, chunk and kernel-width boundary. On
Linux and macOS the kernels read and write buffers that end at an inaccessible
page, so a read or a write past the end is a fault.

Every dispatch arm runs on every CI run, and is asserted by name: the AVX-512
kernels under Intel SDE's emulation, on a runner whose own CPU may lack them;
the AVX2 kernels alone, and the pure-Go arms, forced through `GODEBUG` on
amd64; and on arm64 the NEON kernels, then the pure Go forced the same way,
on Linux and Windows. On macOS the suite itself requires the NEON kernels,
and requires by name the pure Go of the second process it holds them to.
The suite runs on Linux (amd64, arm64),
Windows (amd64, arm64) and macOS (arm64). The assembly is generated, amd64's
from `avo/gen.go` and arm64's from `avo/arm64/gen.go`, regenerated and
compared on every lint, and passes `go vet`.

## Limitations

- On amd64 a single block, 64 bytes or less, is compressed in Go on every
  path; the kernels start at two chunks, and inputs of a chunk or less are
  the same speed everywhere. On arm64 a single block and a lone chunk go to
  scalar assembly, not to NEON.
- The amd64 kernels compute a full group of sixteen chunks whatever they are
  handed. `Write` hands them whole groups while hashing, but the group held
  back at `Sum`, and Bao chunk groups below sixteen chunks, pay a whole kernel
  for what they hold. The NEON kernels take four chunks or eight, and pay to
  the next multiple of four.
- Each amd64 kernel inlines all seven rounds, so the generated assembly is
  long; one routine for both instruction sets would be smaller, at some cost.
- No 32-bit or WebAssembly target is tested.

## Development

Every task runs through `just`: `just lint` and `just test` are the whole
gate; `just gen` regenerates the assembly from `avo/gen.go` and
`avo/arm64/gen.go` (their own module, so avo never enters the library's
dependency graph) and `just lint-generated` proves the committed files are
their output; `just test-isa avx2` and `just test-isa generic` require one
amd64 arm, `just test-isa neon` and `just test-isa generic` one arm64 arm;
`just test-avx512-emulated` runs the kernel and root tests under Intel SDE. The tooling is the
organization's; see
[CONTRIBUTING](https://github.com/corecloser/.github/blob/main/.github/CONTRIBUTING.md).

## Security

Report a vulnerability as the organization's
[SECURITY](https://github.com/corecloser/.github/blob/main/.github/SECURITY.md)
policy says. Two properties worth knowing: a marshaled `Hasher` state carries
its key, and a Bao decoder writes only content it has verified.

## License

[MIT](./LICENSE).
