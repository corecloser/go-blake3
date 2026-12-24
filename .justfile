# This file is the project's own — add recipes below. Keep the import: it
# mounts every shared limen task under `just do ...`.
import '.limen/just/main.just'

# The FIRST recipe defined here becomes `just`'s default.
lint: do::lint::go::default do::lint::go::deadcode do::lint::default lint-generated
fix: do::fix::go::default do::fix::default
test: simd-info do::test::go::unit do::test::go::race do::test::go::cover
# The security workflow runs `just security`.
security: do::security::default
bench: do::perf::go::bench

# The generators live in their own module (avo/go.mod) so that avo never
# enters the main module's graph — do not fold it into the root go.mod.
[doc('Verify internal/kernel/compress_amd64.s and compress_arm64.s are the exact output of their generators under avo/')]
lint-generated:
    #!/usr/bin/env bash
    set -euo pipefail
    # avo embeds its -out argument in the generated header, so a byte-exact
    # comparison must regenerate with the exact command `just gen` runs.
    tmp=$(mktemp -d "${TMPDIR:-/tmp}/blake3-gen.XXXXXX")
    # shellcheck disable=SC2329 # invoked via trap, not dead code
    restore() {
        for arch in amd64 arm64; do
            cp "$tmp/$arch.s" "internal/kernel/compress_$arch.s"
        done
        rm -rf "$tmp"
    }
    for arch in amd64 arm64; do
        cp "internal/kernel/compress_$arch.s" "$tmp/$arch.s"
    done
    trap restore EXIT
    go generate ./internal/kernel
    for arch in amd64 arm64; do
        if ! cmp -s "$tmp/$arch.s" "internal/kernel/compress_$arch.s"; then
            echo "internal/kernel/compress_$arch.s does not match the output of its generator under avo/ — run 'just gen'" >&2
            exit 1
        fi
    done
    # The dispatcher (internal/kernel/cpu.go, cpu_arm64.go) asks the CPU for
    # the extensions the kernels need, and each generator writes what a
    # routine needs above it. A kernel that comes to need another one fails
    # here until the dispatcher asks for it and this list says so.
    requires() {
        sed -n 's|^// Requires: ||p' "internal/kernel/compress_$1.s" | tr ',' '\n' | tr -d ' ' | sort -u | tr '\n' ' '
    }
    needs=$(requires amd64)
    if [ "$needs" != "AVX AVX2 AVX512BW AVX512F " ]; then
        echo "the amd64 kernels require '$needs', not the extensions internal/kernel/cpu.go checks (AVX2; AVX512F and AVX512BW)" >&2
        exit 1
    fi
    needs=$(requires arm64)
    if [ "$needs" != "ASIMD " ]; then
        echo "the arm64 kernels require '$needs', not the extension internal/kernel/cpu_arm64.go checks (ASIMD)" >&2
        exit 1
    fi

[doc('Regenerate internal/kernel/compress_amd64.s and compress_arm64.s from their generators under avo/')]
gen:
    go generate ./internal/kernel

# A green run on a host without AVX-512 says nothing about the AVX-512
# kernels; this names which paths ran. Diagnostic only — never fails.
[doc('Report which BLAKE3 SIMD paths this host can exercise')]
simd-info:
    #!/usr/bin/env bash
    set -euo pipefail
    arch="$(go env GOHOSTARCH)"
    echo "host: $(go env GOHOSTOS)/$arch"
    if [ "$arch" = "arm64" ]; then
        echo "simd: neon available (Advanced SIMD, which every arm64 host has)"
        exit 0
    fi
    if [ "$arch" != "amd64" ]; then
        echo "simd: none (the assembly is amd64 and arm64 only; this host runs the generic implementation)"
        exit 0
    fi
    if [ -r /proc/cpuinfo ]; then
        for feature in avx2 avx512f; do
            if grep -qw "$feature" /proc/cpuinfo; then
                echo "simd: $feature available"
            else
                echo "simd: $feature NOT available"
            fi
        done
    elif command -v sysctl > /dev/null 2>&1; then
        for feature in hw.optional.avx2_0 hw.optional.avx512f; do
            if [ "$(sysctl -n "$feature" 2> /dev/null)" = "1" ]; then
                echo "simd: $feature available"
            else
                echo "simd: $feature NOT available"
            fi
        done
    else
        echo "simd: unknown (no /proc/cpuinfo or sysctl on this host)"
    fi

# The fork's own amd64 figures (README, "Benchmarks"): the three paths on one
# host that has AVX-512, which GitHub's ubuntu runners do on some runs and
# not others. The bench workflow runs this on dispatch and stops, naming the
# host, when the runner lacks avx512f: dispatch again. Emulation says nothing
# about speed, so this is the one lane that needs the real hardware. The
# paths are selected through GODEBUG, which golang.org/x/sys/cpu honours:
# cpu.avx512f=off leaves AVX2, cpu.avx2=off as well leaves the pure Go.
[doc("Benchmark the root package on the AVX-512, AVX2 and pure-Go paths (linux/amd64 with avx512f only)")]
bench-amd64 count="6":
    #!/usr/bin/env bash
    set -euo pipefail
    host="$(go env GOHOSTOS)/$(go env GOHOSTARCH)"
    if [ "$host" != "linux/amd64" ]; then
        echo "bench-amd64: linux/amd64 only; this host is $host" >&2
        exit 1
    fi
    model=$(grep -m1 'model name' /proc/cpuinfo | sed 's/^[^:]*: *//')
    if ! grep -qw avx512f /proc/cpuinfo; then
        echo "bench-amd64: this host ($model) has no avx512f; dispatch again for another runner" >&2
        exit 1
    fi
    out="${LIMEN_BUILD:-.build}/bench"
    mkdir -p "$out"
    {
        echo "host: $model"
        echo "go: $(go version)"
        echo "commit: $(git rev-parse HEAD)"
        echo "date: $(date -u +%Y-%m-%d)"
        echo "count: {{ count }}"
    } | tee "$out/host.txt"
    for path in avx512 avx2 generic; do
        case $path in
            avx512) debug="" ;;
            avx2) debug="cpu.avx512f=off" ;;
            generic) debug="cpu.avx512f=off,cpu.avx2=off" ;;
        esac
        echo "▶ bench-amd64: $path (GODEBUG=$debug)"
        GODEBUG="$debug" go test -run '^$' -bench . -benchmem -count "{{ count }}" . | tee "$out/$path.txt"
    done

# The arm64 figures (README, "Performance"): the NEON kernels and the pure Go
# on one host, the second selected through GODEBUG as test-isa does. Any
# arm64 host has both, so this runs wherever it is asked to, a workstation
# with other work on it included: one test binary, and the two arms in turn,
# round after round, so that what else the host is doing weighs on both
# alike. The figures are that host's, on that day.
[doc("Benchmark the root package on the NEON and pure-Go paths, in alternating rounds (arm64 only)")]
bench-arm64 rounds="6":
    #!/usr/bin/env bash
    set -euo pipefail
    host="$(go env GOHOSTOS)/$(go env GOHOSTARCH)"
    if [ "$(go env GOHOSTARCH)" != "arm64" ]; then
        echo "bench-arm64: arm64 only; this host is $host" >&2
        exit 1
    fi
    model=$(sysctl -n machdep.cpu.brand_string 2> /dev/null || grep -m1 'model name' /proc/cpuinfo 2> /dev/null | sed 's/^[^:]*: *//' || true)
    out="${LIMEN_BUILD:-.build}/bench"
    mkdir -p "$out"
    {
        echo "host: ${model:-unknown} ($host)"
        echo "go: $(go version)"
        echo "commit: $(git rev-parse HEAD)"
        echo "date: $(date -u +%Y-%m-%d)"
        echo "rounds: {{ rounds }}"
    } | tee "$out/host.txt"
    go test -c -o "$out/blake3.test" .
    : > "$out/neon.txt"
    : > "$out/generic.txt"
    for round in $(seq "{{ rounds }}"); do
        for path in neon generic; do
            case $path in
                neon) debug="" ;;
                generic) debug="cpu.asimd=off" ;;
            esac
            echo "▶ bench-arm64: round $round, $path (GODEBUG=$debug)"
            GODEBUG="$debug" "$out/blake3.test" -test.run '^$' -test.bench . -test.benchmem -test.timeout 30m | tee -a "$out/$path.txt"
        done
    done

# One dispatch arm, required. The verify legs run whatever kernels their host
# has and assert nothing about which arm ran; here GODEBUG picks it
# (golang.org/x/sys/cpu honours cpu.<feature>=off) and BLAKE3_REQUIRE_ISA makes
# TestRequiredISA fail unless that arm was taken. On amd64, avx2 turns avx512f
# off, so an AVX-512 host still runs the AVX2 kernels; generic turns both off,
# so the amd64 fallback arms run. avx512 is test-avx512-emulated's: no hosted
# runner guarantees it. On arm64, neon is what every host dispatches, and
# generic turns asimd off, which leaves the pure Go. The Go runtime has no
# option of that name and says so on stderr in every Go process of that run,
# "GODEBUG: unknown cpu feature": the line is expected there. The output is
# captured verbosely because a passing test leaves no trace otherwise, and
# the pass is accepted only if TestRequiredISA is among them.
[doc('Run the suite with one dispatch arm required: avx2 or generic on amd64, neon or generic on arm64')]
test-isa isa:
    #!/usr/bin/env bash
    set -euo pipefail
    arch="$(go env GOHOSTARCH)"
    isa="{{ isa }}"
    case "$arch/$isa" in
        amd64/avx2) debug="cpu.avx512f=off" ;;
        amd64/generic) debug="cpu.avx512f=off,cpu.avx2=off" ;;
        arm64/neon) debug="" ;;
        arm64/generic) debug="cpu.asimd=off" ;;
        amd64/*)
            echo "test-isa: on amd64 the arm is avx2 or generic, not $isa" >&2
            exit 1
            ;;
        arm64/*)
            echo "test-isa: on arm64 the arm is neon or generic, not $isa" >&2
            exit 1
            ;;
        *)
            echo "test-isa: the dispatch arms exist on amd64 and arm64 only; this host is $arch" >&2
            exit 1
            ;;
    esac
    out="${LIMEN_BUILD:-.build}/isa"
    mkdir -p "$out"
    GODEBUG="$debug" BLAKE3_REQUIRE_ISA="$isa" GOTESTSUM_FORMAT=standard-verbose just do test go unit | tee "$out/$isa.log"
    grep -q '^--- PASS: TestRequiredISA' "$out/$isa.log" || {
        echo "test-isa: the tests passed but TestRequiredISA did not run" >&2
        exit 1
    }
    echo "test-isa: the suite passed with the $isa arm required"

# The AVX-512 kernels run only on an amd64 host with avx512f, which GitHub's
# ubuntu runners have on some runs and not others. Intel SDE executes a binary
# under an emulated CPU, so the kernel and root tests run here under Sapphire
# Rapids on any x86-64 Linux host. BLAKE3_REQUIRE_ISA=avx512 makes
# TestRequiredISA fail unless the dispatcher selected the AVX-512 kernels, so a
# pass means those kernels, not a fallback, produced the specification's
# results.
# -force_emulate skx: SDE runs natively whatever the host supports, and on a
# host with AVX-512 the kernels then compute wrong trees at random, their
# vector state lost under Pin across Go's preemption signals. Forced
# emulation of the Skylake-X set, which holds every instruction the kernels
# use (AVX-512F and BW), keeps that state in the emulator on every host (the book's
# upstream page). Pin, which SDE is built on, needs ptrace of its own child:
# the workflow sets kernel.yama.ptrace_scope=0 before this runs.
[doc('Run the kernel and root tests under Intel SDE emulating an AVX-512 CPU (linux/amd64 only)')]
test-avx512-emulated:
    #!/usr/bin/env bash
    set -euo pipefail
    host="$(go env GOHOSTOS)/$(go env GOHOSTARCH)"
    if [ "$host" != "linux/amd64" ]; then
        echo "test-avx512-emulated: Intel SDE runs on linux/amd64 only; this host is $host" >&2
        exit 1
    fi
    if [ "$(cat /proc/sys/kernel/yama/ptrace_scope 2>/dev/null || echo 0)" != "0" ]; then
        echo "test-avx512-emulated: kernel.yama.ptrace_scope must be 0 for SDE to run its child" >&2
        exit 1
    fi
    url=$(limen pins get intel-sde url)
    sha256=$(limen pins get intel-sde sha256)
    mkdir -p build/sde
    kit=build/sde/sde.tar.xz
    if [ ! -f "$kit" ] || ! echo "$sha256  $kit" | sha256sum -c --status; then
        curl --proto '=https' --tlsv1.2 -fsSL --retry 5 --retry-delay 3 -o "$kit" "$url"
        echo "$sha256  $kit" | sha256sum -c --status
    fi
    rm -rf build/sde/kit
    mkdir -p build/sde/kit
    tar -xJf "$kit" -C build/sde/kit --strip-components=1
    # Every run under SDE is bounded: a test binary printed its last line
    # there and never exited, and the job ran to its own limit. Its output
    # goes into a file, which nothing SDE started can hold open as it could a
    # pipe, and is printed once the run is over.
    bound=300
    emulated() {
        local log=$1 status=0
        shift
        timeout --kill-after=10 "$bound" build/sde/kit/sde64 -spr -force_emulate skx -- "$@" -test.v >"$log" 2>&1 || status=$?
        cat "$log"
        case "$status" in
            0) ;;
            124 | 137)
                echo "test-avx512-emulated: $1 had not exited under SDE after ${bound}s; its last line: $(tail -n 1 "$log")" >&2
                exit 1
                ;;
            *) exit "$status" ;;
        esac
    }
    go test -c -o build/sde/kernel.test ./internal/kernel
    BLAKE3_REQUIRE_ISA=avx512 emulated build/sde/test.log build/sde/kernel.test
    grep -q '^--- PASS: TestRequiredISA' build/sde/test.log || {
        echo "test-avx512-emulated: the tests passed but TestRequiredISA did not run" >&2
        exit 1
    }
    # The same CPU with AVX512BW taken away, which is a CPU no runner has:
    # the dispatcher must then take the AVX2 kernels, since the AVX-512 ones
    # use an AVX512BW instruction. TestRequiredISA fails when it does not.
    GODEBUG=cpu.avx512bw=off BLAKE3_REQUIRE_ISA=avx2 emulated build/sde/test-nobw.log build/sde/kernel.test
    grep -q '^--- PASS: TestRequiredISA' build/sde/test-nobw.log || {
        echo "test-avx512-emulated: without AVX512BW the tests passed but TestRequiredISA did not run" >&2
        exit 1
    }
    # The root package on the same emulated CPU, which the run above has
    # proved dispatches the kernels: Write holds a whole group back there
    # and deals whole groups out, a path no other lane reaches under AVX-512
    # unless a verify host happens to have it.
    go test -c -o build/sde/blake3.test .
    emulated build/sde/test-root.log build/sde/blake3.test
    echo "test-avx512-emulated: kernel and root tests passed under SDE on the AVX-512 kernels"
