package parser

import (
	"bytes"
	"encoding/binary"
	"testing"
)

type negOffsetTracker struct {
	data    []byte
	negRead bool
}

func (r *negOffsetTracker) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		r.negRead = true
	}
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestIndexNodeHeaderScanSlackRejectsOverflowedStart(t *testing.T) {
	buf := make([]byte, 0x200)
	profile := NewNTFSProfile()
	// Offset_to_end_index_entry >= 0x80000000 overflows int32 to negative (-256).
	binary.LittleEndian.PutUint32(buf[profile.Off_INDEX_NODE_HEADER_Offset_to_end_index_entry:], 0xffffff00)
	binary.LittleEndian.PutUint32(buf[profile.Off_INDEX_NODE_HEADER_SizeOfEntriesAlloc:], 0x100)

	tracker := &negOffsetTracker{data: buf}
	ntfs := &NTFSContext{Profile: profile}
	node := profile.INDEX_NODE_HEADER(tracker, 0)

	got := node.ScanSlack(ntfs)
	if tracker.negRead {
		t.Fatalf("ScanSlack attempted negative-offset reads due to uint32->int32 overflow")
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 records, got %d", len(got))
	}
}
