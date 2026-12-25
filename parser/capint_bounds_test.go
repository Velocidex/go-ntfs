package parser

import (
	"bytes"
	"math"
	"testing"
)

func TestCapIntClampsNegative(t *testing.T) {
	if got := CapInt64(-1, 100); got != 0 {
		t.Fatalf("CapInt64(-1, 100) = %d, want 0", got)
	}
	if got := CapInt64(math.MinInt64, 100); got != 0 {
		t.Fatalf("CapInt64(MinInt64, 100) = %d, want 0", got)
	}
	if got := CapInt32(-1, 100); got != 0 {
		t.Fatalf("CapInt32(-1, 100) = %d, want 0", got)
	}
}

func TestDecodeStandardIndexHeaderNegativeLengthNoPanic(t *testing.T) {
	ntfs := &NTFSContext{Profile: NewNTFSProfile()}
	_, _ = DecodeSTANDARD_INDEX_HEADER(ntfs, bytes.NewReader(nil), 0, -1)
}

func TestMappedReaderDecompressOverflowNoPanic(t *testing.T) {
	mr := &MappedReader{
		CompressedLength: math.MaxInt64,
		ClusterSize:      4096,
	}
	// Overflowing CompressedLength*cluster_size must cap cleanly at MAX_DECOMPRESSED_FILE instead of wrapping negative.
	_, _ = mr.Decompress(bytes.NewReader(nil), 4096)

	mrNeg := &MappedReader{
		CompressedLength: -1,
		ClusterSize:      4096,
	}
	out, err := mrNeg.Decompress(bytes.NewReader(nil), 4096)
	if err != nil || len(out) != 0 {
		t.Fatalf("expected (nil, nil) for negative CompressedLength, got len=%d err=%v", len(out), err)
	}
}
