package parser

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"testing"
	"time"
	"unicode/utf16"
)

// Tests for CarveUSN(start, size): start is an absolute offset into the
// stream, size is a length in bytes from start, and DiskOffset is always
// absolute. A record is reported when it BEGINS in [start, start+size).

const carveCluster = 0x200 // read buffer = 1 MiB

// putRaw writes a USN_RECORD_V2 with a raw UTF-16LE name at offset.
func putRaw(buf []byte, offset int64, mft uint64, name []byte) int64 {
	length := (60 + int64(len(name)) + 7) &^ 7
	rec := buf[offset : offset+length]
	for i := range rec {
		rec[i] = 0
	}
	binary.LittleEndian.PutUint32(rec[0:], uint32(length))
	binary.LittleEndian.PutUint16(rec[4:], 2)
	binary.LittleEndian.PutUint64(rec[8:], mft|1<<48)
	binary.LittleEndian.PutUint64(rec[16:], 5|1<<48)
	binary.LittleEndian.PutUint64(rec[24:], uint64(offset))
	ts := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	binary.LittleEndian.PutUint64(rec[32:], uint64(ts.Unix()+11644473600)*10000000)
	binary.LittleEndian.PutUint32(rec[40:], 0x100)
	binary.LittleEndian.PutUint16(rec[56:], uint16(len(name)))
	binary.LittleEndian.PutUint16(rec[58:], 60)
	copy(rec[60:], name)
	return length
}

func u16le(units ...uint16) []byte {
	out := []byte{}
	for _, u := range units {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

func asciiName(s string) []byte {
	return u16le(utf16.Encode([]rune(s))...)
}

// makeJournal returns n records "fileNN.txt" at known absolute offsets.
func makeJournal(n int, base int64) ([]byte, []int64, []int64) {
	data := make([]byte, base+int64(n)*128+0x100)
	offsets := []int64{}
	lengths := []int64{}
	off := base
	for i := 0; i < n; i++ {
		l := putRaw(data, off, uint64(1000+i), asciiName(fmt.Sprintf("file%02d.txt", i)))
		offsets = append(offsets, off)
		lengths = append(lengths, l)
		off += l
	}
	return data, offsets, lengths
}

func carveOffsets(t *testing.T, r io.ReaderAt, from, size int64) []int64 {
	t.Helper()
	return carveWith(t, r, from, size, nil)
}

func carveWith(t *testing.T, r io.ReaderAt, from, size int64,
	each func(*USNCarvedRecord)) []int64 {
	t.Helper()
	ctx := newTestContext(carveCluster)
	done := make(chan []int64, 1)
	go func() {
		got := []int64{}
		for item := range CarveUSN(context.Background(), ctx, r, from, size) {
			if int64(item.Usn()) != item.DiskOffset {
				t.Errorf("record at %#x has Usn %#x: misaligned/relative", item.DiskOffset, item.Usn())
			}
			if each != nil {
				each(item)
			}
			got = append(got, item.DiskOffset)
		}
		done <- got
	}()
	select {
	case got := <-done:
		return got
	case <-time.After(120 * time.Second):
		t.Fatalf("CarveUSN did not terminate")
		return nil
	}
}

func eq(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func expectOffsets(t *testing.T, name string, got, want []int64) {
	t.Helper()
	if !eq(got, want) {
		t.Errorf("%s: got %#x want %#x", name, got, want)
	}
}

// REPRODUCTION: start= was ignored (all records returned from offset 0).
func TestCarveStartSkipsEarlierRecords(t *testing.T) {
	data, offs, _ := makeJournal(20, 0x40)
	size := int64(len(data))
	expectOffsets(t, "start=0", carveOffsets(t, bytes.NewReader(data), 0, size), offs)
	expectOffsets(t, "start=rec7", carveOffsets(t, bytes.NewReader(data), offs[7], size-offs[7]), offs[7:])
	expectOffsets(t, "start=1", carveOffsets(t, bytes.NewReader(data), 1, size-1), offs)
	// start mid-record 7: first record is 8, never a partial 7
	expectOffsets(t, "start=mid7", carveOffsets(t, bytes.NewReader(data), offs[7]+8, size), offs[8:])
	expectOffsets(t, "start=rec7+1", carveOffsets(t, bytes.NewReader(data), offs[7]+1, size), offs[8:])
}

func TestCarveLengthIsFromStart(t *testing.T) {
	data, offs, lens := makeJournal(20, 0x40)
	r := bytes.NewReader(data)
	// [offs[5], offs[5]+lens[5]+lens[6]) holds records 5 and 6 exactly.
	expectOffsets(t, "len=2 records", carveOffsets(t, r, offs[5], lens[5]+lens[6]), offs[5:7])
	// end exactly at record 7's first byte: 7 excluded
	expectOffsets(t, "end==begin of 7", carveOffsets(t, r, offs[5], offs[7]-offs[5]), offs[5:7])
	// end one byte into record 7: 7 begins before end, so included whole
	expectOffsets(t, "end mid 7", carveOffsets(t, r, offs[5], offs[7]-offs[5]+1), offs[5:8])
}

func TestCarveStartBoundaries(t *testing.T) {
	data, offs, _ := makeJournal(5, 0x40)
	r := bytes.NewReader(data)
	size := int64(len(data))
	expectOffsets(t, "start=size", carveOffsets(t, r, size, 100), []int64{})
	expectOffsets(t, "start>size", carveOffsets(t, r, size+12345, 100), []int64{})
	expectOffsets(t, "size=0", carveOffsets(t, r, 0, 0), []int64{})
	expectOffsets(t, "size<0", carveOffsets(t, r, 0, -5), []int64{})
	expectOffsets(t, "empty", carveOffsets(t, bytes.NewReader(nil), 0, 0), []int64{})
	expectOffsets(t, "empty+start", carveOffsets(t, bytes.NewReader(nil), 100, 100), []int64{})
	expectOffsets(t, "size overflow", carveOffsets(t, r, offs[2], int64(1<<63-1)), offs[2:])
	expectOffsets(t, "start<0 is 0", carveOffsets(t, r, -100, size+100), offs)
}

func TestCarveCorruptRecordAtStart(t *testing.T) {
	for _, mut := range []string{"length", "major"} {
		data, offs, _ := makeJournal(10, 0x40)
		switch mut {
		case "length":
			binary.LittleEndian.PutUint32(data[offs[3]:], 0xFFFFFF)
		case "major":
			data[offs[3]+4] = 9
		}
		got := carveOffsets(t, bytes.NewReader(data), offs[3], int64(len(data)))
		expectOffsets(t, "corrupt@start "+mut, got, offs[4:])
	}
}

func TestCarveStrangeNamesSameWithAndWithoutStart(t *testing.T) {
	names := [][]byte{
		u16le(utf16.Encode([]rune("é日本語.txt"))...),
		u16le(0x05D0, 0x05E9, 0x05DC, 0x05D5, 0x05DD, 0x202E, 'x'), // Hebrew + RLO
		u16le(utf16.Encode([]rune("😀.txt"))...),
		u16le('a', 0xD800, 'b'), // lone high surrogate
		u16le(0xFEFF, 'b', 0x0001, 0x000D, 0x000A),
	}
	data := make([]byte, 0x2000)
	off := int64(0x40)
	offs := []int64{}
	for i, n := range names {
		offs = append(offs, off)
		off += putRaw(data, off, uint64(i), n)
	}
	collect := func(from int64) map[int64]string {
		m := map[int64]string{}
		carveWith(t, bytes.NewReader(data), from, int64(len(data)), func(r *USNCarvedRecord) {
			m[r.DiskOffset] = r.Filename()
		})
		return m
	}
	all := collect(0)
	if len(all) != len(names) {
		t.Fatalf("carved %d of %d names", len(all), len(names))
	}
	part := collect(offs[2])
	if len(part) != len(names)-2 {
		t.Fatalf("with start carved %d, want %d", len(part), len(names)-2)
	}
	for o, n := range part {
		if all[o] != n {
			t.Errorf("name at %#x differs with start: %q vs %q", o, n, all[o])
		}
	}
}

func TestCarveDuplicateRecordBytes(t *testing.T) {
	data := make([]byte, 0x1000)
	l := putRaw(data, 0x40, 7, asciiName("dup.txt"))
	copy(data[0x40+l:], data[0x40:0x40+l]) // identical bytes, incl. Usn field
	// second copy's Usn field says 0x40, so check offsets only
	ctx := newTestContext(carveCluster)
	got := []int64{}
	for item := range CarveUSN(context.Background(), ctx, bytes.NewReader(data), 0x40, 0x800) {
		got = append(got, item.DiskOffset)
	}
	expectOffsets(t, "dups", got, []int64{0x40, 0x40 + l})
	got = got[:0]
	for item := range CarveUSN(context.Background(), ctx, bytes.NewReader(data), 0x40+l, 0x800) {
		got = append(got, item.DiskOffset)
	}
	expectOffsets(t, "dups from 2nd", got, []int64{0x40 + l})
}

// A valid-looking record header embedded in a long name, and the real
// record around it, must never be reported when they begin before start.
func TestCarveHostileStraddlingHeader(t *testing.T) {
	data := make([]byte, 0x2000)
	inner := make([]byte, 128)
	il := putRaw(inner, 0, 99, asciiName("fake.txt"))
	name := bytes.Repeat([]byte{'A', 0}, 8)
	name = append(name, inner[:il]...)
	name = append(name, bytes.Repeat([]byte{'B', 0}, 4)...)
	putRaw(data, 0x40, 1, name)
	// the fake begins at name offset 16 + 60 header bytes (8-aligned)
	fakeAt := int64(0x40 + 60 + 16)
	if fakeAt%8 != 0 {
		fakeAt = (fakeAt + 7) &^ 7
	}
	for _, from := range []int64{0x48, fakeAt + 1, fakeAt + 8} {
		got := carveOffsets(t, bytes.NewReader(data), from, int64(len(data)))
		for _, o := range got {
			if o < from {
				t.Errorf("start=%#x: record %#x begins before start", from, o)
			}
		}
	}
}

type flakyReader struct {
	r     io.ReaderAt
	calls int
	okFor int
}

func (f *flakyReader) ReadAt(p []byte, off int64) (int, error) {
	f.calls++
	if f.calls > f.okFor {
		return 0, errors.New("simulated I/O error")
	}
	return f.r.ReadAt(p, off)
}

func TestCarveReaderErrorMidScan(t *testing.T) {
	const buffer = 1024 * 1024
	data := make([]byte, 3*buffer)
	putRaw(data, 0x1000, 1, asciiName("early.txt"))
	putRaw(data, 2*buffer+0x1000, 2, asciiName("late.txt"))
	f := &flakyReader{r: bytes.NewReader(data), okFor: 1}
	expectOffsets(t, "error mid scan", carveOffsets(t, f, 0, int64(len(data))), []int64{0x1000})
	f = &flakyReader{r: bytes.NewReader(data), okFor: 0}
	expectOffsets(t, "error first read", carveOffsets(t, f, 0, int64(len(data))), []int64{})
	expectOffsets(t, "short read", carveOffsets(t, bytes.NewReader(data[:40]), 0, 1<<20), []int64{})
}

func TestCarveNothingInIt(t *testing.T) {
	for seed := int64(0); seed < 3; seed++ {
		rng := rand.New(rand.NewSource(time.Now().UnixNano() + seed*7919))
		data := make([]byte, 1<<20)
		rng.Read(data)
		from := int64(rng.Intn(1 << 19))
		expectOffsets(t, fmt.Sprintf("random seed %d", seed),
			carveOffsets(t, bytes.NewReader(data), from, int64(len(data))-from), []int64{})
		zeros := make([]byte, 1<<20)
		expectOffsets(t, "zeros", carveOffsets(t, bytes.NewReader(zeros), from, int64(len(zeros))-from), []int64{})
	}
}

// sparseReader is a virtual stream of zeros of a huge size with explicit
// islands of real bytes. It never allocates the zero regions.
type sparseReader struct {
	size    int64
	islands map[int64][]byte
}

func (s *sparseReader) ReadAt(p []byte, off int64) (int, error) {
	if off >= s.size {
		return 0, io.EOF
	}
	n := int64(len(p))
	eof := false
	if off+n > s.size {
		n = s.size - off
		eof = true
	}
	for i := int64(0); i < n; i++ {
		p[i] = 0
	}
	for base, b := range s.islands {
		lo, hi := base, base+int64(len(b))
		if hi <= off || lo >= off+n {
			continue
		}
		for pos := lo; pos < hi; pos++ {
			if pos < off || pos >= off+n {
				continue
			}
			p[pos-off] = b[pos-base]
		}
	}
	if eof {
		return int(n), io.EOF
	}
	return int(n), nil
}

// makeJournalAt builds records whose Usn equals their ABSOLUTE offset.
func makeJournalAt(n int, base int64) ([]byte, []int64) {
	data := make([]byte, int64(n)*128)
	offs := []int64{}
	off := int64(0)
	for i := 0; i < n; i++ {
		l := putRaw(data, off, uint64(i), asciiName(fmt.Sprintf("big%02d.txt", i)))
		binary.LittleEndian.PutUint64(data[off+24:], uint64(base+off))
		offs = append(offs, base+off)
		off += l
	}
	return data, offs
}

func TestCarveStartAbove4GBSparse(t *testing.T) {
	base := int64(5)<<32 + 0x1000
	data, offs := makeJournalAt(10, base)
	s := &sparseReader{size: base + int64(len(data)) + 0x10000, islands: map[int64][]byte{base: data}}
	expectOffsets(t, "from below records", carveOffsets(t, s, base-0x2000, 0x20000), offs)
	expectOffsets(t, "from rec4", carveOffsets(t, s, offs[4], 0x20000), offs[4:])
	expectOffsets(t, "from past EOF", carveOffsets(t, s, s.size+1, 100), []int64{})
}

// Resource budget: run time must scale with length, not with start.
func TestCarveRunTimeScalesWithLengthNotStart(t *testing.T) {
	for _, total := range []int64{100 << 20, 1 << 30} {
		base := total - (1 << 20)
		data, offs := makeJournalAt(3, base)
		s := &sparseReader{size: total, islands: map[int64][]byte{base: data}}
		t0 := time.Now()
		got := carveOffsets(t, s, total-(2<<20), 2<<20)
		el := time.Since(t0)
		expectOffsets(t, "near end", got, offs)
		t.Logf("total=%dMB start near end, length 2MB: %v", total>>20, el)
		t1 := time.Now()
		carveOffsets(t, s, 0, 2<<20)
		t.Logf("total=%dMB start=0, length 2MB: %v", total>>20, time.Since(t1))
		if el > 5*time.Second {
			t.Errorf("run time %v does not scale with length", el)
		}
	}
}
