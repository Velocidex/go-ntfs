package parser

import (
	"bytes"
	"testing"
)

func TestBootSectorBlockCountZeroClusterSize(t *testing.T) {
	profile := NewNTFSProfile()
	buf := make([]byte, 512)
	boot := profile.NTFS_BOOT_SECTOR(bytes.NewReader(buf), 0)
	if got := boot.BlockCount(); got != 0 {
		t.Fatalf("expected BlockCount() == 0 when ClusterSize() == 0, got %d", got)
	}
}
