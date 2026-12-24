package kernel

import "golang.org/x/sys/cpu"

// haveNEON gates every assembly routine in compress_arm64.s, the scalar ones
// included: off, the whole package is the pure-Go code.
//
// The NEON kernels need Advanced SIMD alone, which the generated file names
// in its "Requires:" lines, and every arm64 CPU Go runs on has it. The flag
// is asked of the CPU all the same because GODEBUG=cpu.asimd=off then turns
// the kernels off, which is how the pure-Go arm is run on arm64.
//
//nolint:gochecknoglobals // the CPU's features, detected once at init and only read after
var haveNEON = cpu.ARM64.HasASIMD
