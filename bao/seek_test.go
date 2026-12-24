package bao_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	"go.farcloser.world/blake3/v2/bao"
)

// sequential hides what else a reader can do: ExtractSlice reads it through.
type sequential struct{ io.Reader }

// unseekable is an io.Seeker that cannot seek, as a pipe is.
type unseekable struct{ io.Reader }

var errUnseekable = errors.New("illegal seek")

func (unseekable) Seek(int64, int) (int64, error) { return 0, errUnseekable }

// seekCounter counts the bytes read through it, and seeks.
type seekCounter struct {
	r *bytes.Reader
	n int
}

func (c *seekCounter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n

	return n, err
}

func (c *seekCounter) Seek(offset int64, whence int) (int64, error) { return c.r.Seek(offset, whence) }

// stuck seeks nowhere but where it is: it passes the seek that moves nothing,
// and fails the next.
type stuck struct{ io.Reader }

func (stuck) Seek(offset int64, _ int) (int64, error) {
	if offset == 0 {
		return 0, nil
	}

	return 0, errUnseekable
}

// ended is a reader whose Seek refuses a place past its end, as a file of
// testing/fstest or of embed does.
type ended struct{ r *bytes.Reader }

func (e ended) Read(p []byte) (int, error) { return e.r.Read(p) }

func (e ended) Seek(offset int64, whence int) (int64, error) {
	if at := e.r.Size() - int64(e.r.Len()) + offset; whence != io.SeekCurrent || at > e.r.Size() {
		return 0, errUnseekable
	}

	return e.r.Seek(offset, whence)
}

// sliceStart is where the content given to ExtractSlice beside an outboard
// tree must start, as ExtractSlice documents it.
func sliceStart(offset, length, size, leaf uint64) uint64 {
	if length == 0 && offset == size && size > 0 {
		offset--
	}

	return offset / leaf * leaf
}

// extraction is what one ExtractSlice made and left.
type extraction struct {
	slice []byte
	left  int // bytes not read, of data and tree together
	err   error
}

// extract runs ExtractSlice on an encoding in memory, the reader the tree
// comes from wrapped by wrap.
func extract(
	format bao.Encoding,
	data, enc []byte,
	offset, length uint64,
	wrap func(*bytes.Reader) io.Reader,
) extraction {
	var (
		slice   bytes.Buffer
		content = bytes.NewReader(enc)
		tree    = bytes.NewReader(nil)
		err     error
	)

	if format.Outboard {
		start := sliceStart(offset, length, uint64(len(data)), uint64(groupSize(format.Group)))
		content, tree = bytes.NewReader(data[start:]), bytes.NewReader(enc)
		err = format.ExtractSlice(&slice, content, wrap(tree), offset, length)
	} else {
		err = format.ExtractSlice(&slice, wrap(content), tree, offset, length)
	}

	return extraction{slice.Bytes(), content.Len() + tree.Len(), err}
}

func through(r *bytes.Reader) io.Reader { return sequential{r} }
func seeking(r *bytes.Reader) io.Reader { return r }
func piped(r *bytes.Reader) io.Reader   { return unseekable{r} }
func stuckAt(r *bytes.Reader) io.Reader { return stuck{r} }
func endedAt(r *bytes.Reader) io.Reader { return ended{r} }
func formats() []bao.Encoding {
	return []bao.Encoding{{}, {Outboard: true}, {Group: 2}, {Group: 2, Outboard: true}}
}

// TestContractExtractSliceSeeks: "what lies before the slice is skipped, not
// read", "the reader is left where reading would leave it", and "a reader
// that refuses a seek [...] is read from there on". A reader that seeks, one
// read through, one that cannot seek, one that can only where it is and one
// that will not past its end give the same slice, which verifies, and are
// left at the same place.
func TestContractExtractSliceSeeks(t *testing.T) {
	t.Parallel()

	all := cData(t, 300*1024+7)

	for _, format := range formats() {
		leaf := uint64(groupSize(format.Group))

		for _, size := range []uint64{0, 1, 1023, 1024, 1025, 4096, 4097, 9*1024 + 1, 64 * 1024, uint64(len(all))} {
			data := all[:size]
			enc, root := format.EncodeBuf(data)

			for _, offset := range []uint64{0, 1, leaf - 1, leaf, leaf + 1, size / 2, size / 3 * 2, size - 1, size} {
				for _, length := range []uint64{0, 1, leaf, 2*leaf + 3, size - offset} {
					if offset > size || length > size-offset {
						continue
					}

					want := extract(format, data, enc, offset, length, through)
					if want.err != nil {
						t.Fatalf("%+v, %d bytes, slice %d+%d, read through: %v", format, size, offset, length, want.err)
					}

					if out, err := format.VerifySlice(want.slice, offset, length, root); err != nil ||
						!bytes.Equal(out, data[offset:offset+length]) {
						t.Fatalf("%+v, %d bytes, slice %d+%d: the slice read through does not verify: %v",
							format, size, offset, length, err)
					}

					for name, wrap := range map[string]func(*bytes.Reader) io.Reader{
						"seeking": seeking, "a pipe": piped, "stuck where it is": stuckAt, "no seek past its end": endedAt,
					} {
						got := extract(format, data, enc, offset, length, wrap)
						if got.err != nil || !bytes.Equal(got.slice, want.slice) || got.left != want.left {
							t.Errorf("%+v, %d bytes, slice %d+%d, %s: %v, the same slice %t, %d bytes left, want %d",
								format, size, offset, length, name, got.err, bytes.Equal(got.slice, want.slice),
								got.left, want.left)
						}
					}
				}
			}
		}
	}
}

// TestContractExtractSliceSkips: "skipped, not read, but for the last byte of
// each part skipped". For the last chunk of 1024, the tree is ten parents
// deep, and before each parent's right child is a left one to skip.
// Outboard, the tree's reader gives the header, the ten parents, and a byte
// for each of the nine left children that hold a parent, the tenth being a
// chunk, which is content. Combined, the one reader gives the header, the
// ten parents, a byte for each of the ten left children, and the chunk.
func TestContractExtractSliceSkips(t *testing.T) {
	t.Parallel()

	const (
		chunk  = 1024
		header = 8
		parent = 64
		deep   = 10
	)

	data := cData(t, chunk<<deep)
	last := uint64(len(data) - chunk)

	outboard := bao.Encoding{Outboard: true}
	obd, root := outboard.EncodeBuf(data)
	tree := &seekCounter{r: bytes.NewReader(obd)}

	var slice bytes.Buffer
	if err := outboard.ExtractSlice(&slice, bytes.NewReader(data[last:]), tree, last, chunk); err != nil {
		t.Fatal(err)
	}

	if want := header + deep*parent + (deep - 1); tree.n != want {
		t.Errorf("outboard: %d bytes read of a tree of %d, want %d", tree.n, len(obd), want)
	}

	if out, err := outboard.VerifySlice(
		slice.Bytes(),
		last,
		chunk,
		root,
	); err != nil ||
		!bytes.Equal(out, data[last:]) {
		t.Errorf("outboard: the slice does not verify: %v", err)
	}

	combined := bao.Encoding{}
	enc, _ := combined.EncodeBuf(data)
	whole := &seekCounter{r: bytes.NewReader(enc)}

	slice.Reset()

	if err := combined.ExtractSlice(&slice, whole, nil, last, chunk); err != nil {
		t.Fatal(err)
	}

	if want := header + deep*parent + deep + chunk; whole.n != want {
		t.Errorf("combined: %d bytes read of an encoding of %d, want %d", whole.n, len(enc), want)
	}

	if out, err := combined.VerifySlice(
		slice.Bytes(),
		last,
		chunk,
		root,
	); err != nil ||
		!bytes.Equal(out, data[last:]) {
		t.Errorf("combined: the slice does not verify: %v", err)
	}
}

// TestContractExtractSliceSeeksCut: "an encoding cut short there is
// io.ErrUnexpectedEOF all the same". Whatever is cut off the reader the tree
// comes from, the reader that seeks fails as the one read through does, and
// has written what it has: one that seeks past its end, and one that refuses
// to.
func TestContractExtractSliceSeeksCut(t *testing.T) {
	t.Parallel()

	for _, format := range formats() {
		leaf := uint64(groupSize(format.Group))

		for _, groups := range []uint64{3, 9} {
			data := cData(t, int(groups*leaf))
			enc, _ := format.EncodeBuf(data)

			for at := range groups {
				offset := at * leaf

				for cut := 1; cut <= len(enc); cut += 1 + cut/8 {
					short := enc[:len(enc)-cut]

					want := extract(format, data, short, offset, leaf, through)

					for name, wrap := range map[string]func(*bytes.Reader) io.Reader{
						"seeking": seeking, "no seek past its end": endedAt,
					} {
						got := extract(format, data, short, offset, leaf, wrap)

						if (want.err == nil) != (got.err == nil) ||
							errors.Is(want.err, io.ErrUnexpectedEOF) != errors.Is(got.err, io.ErrUnexpectedEOF) ||
							!bytes.Equal(want.slice, got.slice) {
							t.Errorf(
								"%+v, %d groups, group %d, %d bytes cut, %s: %v with %d bytes written, read through %v with %d",
								format,
								groups,
								at,
								cut,
								name,
								got.err,
								len(got.slice),
								want.err,
								len(want.slice),
							)
						}
					}
				}
			}
		}
	}

	// The case only the last byte tells: of three chunks the third, beside an
	// outboard tree cut in the parent of the first two. Nothing of the tree
	// is read after what is skipped.
	outboard := bao.Encoding{Outboard: true}
	data := cData(t, 3*1024)
	obd, _ := outboard.EncodeBuf(data)

	for _, cut := range []int{1, 63, 64} {
		for name, wrap := range map[string]func(*bytes.Reader) io.Reader{
			"seeking": seeking, "no seek past its end": endedAt,
		} {
			got := extract(outboard, data, obd[:len(obd)-cut], 2*1024, 1024, wrap)
			if !errors.Is(got.err, io.ErrUnexpectedEOF) {
				t.Errorf(
					"a tree cut by %d bytes in what is skipped, %s: %v, want io.ErrUnexpectedEOF",
					cut,
					name,
					got.err,
				)
			}
		}
	}
}

// TestContractExtractSliceSeeksDeclaredLength: a header that declares more
// content than a file holds is an encoding cut short, to the reader that
// seeks as to the one read through: no seek is made that a position cannot
// hold.
func TestContractExtractSliceSeeksDeclaredLength(t *testing.T) {
	t.Parallel()

	for _, declared := range []uint64{1 << 62, 1<<62 + 1, 1 << 63, math.MaxUint64} {
		// The header, the root, and nothing of what the root is the parent of.
		enc := binary.LittleEndian.AppendUint64(nil, declared)
		enc = append(enc, make([]byte, 64)...)

		for _, format := range []bao.Encoding{{}, {Outboard: true}} {
			for name, wrap := range map[string]func(*bytes.Reader) io.Reader{"seeking": seeking, "read through": through} {
				var slice bytes.Buffer

				err := format.ExtractSlice(
					&slice,
					wrap(bytes.NewReader(enc)),
					wrap(bytes.NewReader(enc)),
					declared-1,
					1,
				)
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Errorf("%+v, %d bytes declared, %s: %v, want io.ErrUnexpectedEOF", format, declared, name, err)
				}
			}
		}
	}
}

// BenchmarkExtractSlice: one chunk from the middle of 16 MiB, its encoding in
// a file, with seeks and read through.
func BenchmarkExtractSlice(b *testing.B) {
	const chunk = 1024

	data := make([]byte, 16<<20)
	offset := uint64(len(data) / 2)

	for _, format := range []bao.Encoding{{}, {Outboard: true}} {
		enc, _ := format.EncodeBuf(data)

		path := filepath.Join(b.TempDir(), "encoding")
		if err := os.WriteFile(path, enc, 0o600); err != nil {
			b.Fatal(err)
		}

		file, err := os.Open(path)
		if err != nil {
			b.Fatal(err)
		}

		b.Cleanup(func() { _ = file.Close() })

		for _, read := range []struct {
			name string
			from io.Reader
		}{{"seeking", file}, {"read through", sequential{file}}} {
			b.Run(fmt.Sprintf("outboard=%t/%s", format.Outboard, read.name), func(b *testing.B) {
				for b.Loop() {
					if _, err := file.Seek(0, io.SeekStart); err != nil {
						b.Fatal(err)
					}

					// Combined, the file is the data and the tree is ignored.
					content, tree := read.from, read.from
					if format.Outboard {
						content = bytes.NewReader(data[offset:])
					}

					if err := format.ExtractSlice(io.Discard, content, tree, offset, chunk); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
