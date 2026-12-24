package kernel

// The directives live here, in a file with no build constraints, rather than
// in compress_amd64.go and compress_arm64.go: `go generate` only scans files
// that match the host's build context, so a directive in an amd64-only file
// would silently not run on other machines.
//go:generate go run -C ../../avo . -out ../internal/kernel/compress_amd64.s
//go:generate go run -C ../../avo ./arm64 -out ../internal/kernel/compress_arm64.s
