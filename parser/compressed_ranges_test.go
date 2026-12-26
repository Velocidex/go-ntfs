package parser_test

import (
	"crypto/md5"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"www.velocidex.com/golang/go-ntfs/parser"
)

// test_data/compressed_split_units.ntfs.gz is a 32 MiB volume built with
// ntfs-3g on which /logs/u_ex.log (2,098,298 bytes) is NTFS compressed
// and seven of its compression units have their compressed clusters
// split over two runs (for example 5 + 4 clusters, then 7 sparse).
// ReadAt always handled those; Ranges() used to describe them by their
// compressed layout and report the tail of each such unit as sparse,
// so sparse-aware readers dropped 28,672 bytes per unit.
func TestCompressionUnitSplitOverRuns(t *testing.T) {
	checkWholeFile(t, openGzipImage(t, "compressed_split_units.ntfs.gz"),
		"/logs/u_ex.log", 2098298, "abb21eadd1faf4b3c03d198d75976e0e")
}

// test_data/compressed_shared_runs.ntfs.gz is an 8 MiB volume built with
// ntfs-3g. The files in /c are NTFS compressed, and some of their runs
// belong to two compression units:
//
//   - A unit of zeros has no clusters. After a compressed unit, both
//     sparse runs are stored as one (2 clusters, then 30 sparse).
//   - A unit which can not be compressed is split over two runs, and the
//     second one continues in the next unit (3 clusters, then 15
//     clusters, then 14 sparse).
//
// These units used to be dropped, and the rest of the file moved forward.
func TestCompressionUnitsWithSharedRuns(t *testing.T) {
	ntfs_ctx := openGzipImage(t, "compressed_shared_runs.ntfs.gz")

	for _, file := range []struct {
		name, md5    string
		size         int64
		sparse_bytes int64
	}{
		{"text_zero_text.bin", "e7b0e40802110e5ca584a340f60e69f3", 0x40000, 0x10000},
		{"text_zerotail.bin", "381d7645d006efe6084461d6a79c8a81", 0x50000, 0x30000},
		{"text_16zero_text.bin", "57fe5069b7435262afe226394128af93", 0x130000, 0x100000},
		{"random_zero_text.bin", "5749b78209413edaf9f07a41699f006a", 0x40000, 0x10000},
		{"random_text_split.bin", "d83615c9cbb33379f7618f388006d552", 0x40000, 0},
	} {
		t.Run(file.name, func(t *testing.T) {
			data, err := parser.GetDataForPath(ntfs_ctx, "/c/"+file.name)
			require.NoError(t, err)

			buf := make([]byte, file.size)
			n, err := data.ReadAt(buf, 0)
			assert.True(t, err == nil || err == io.EOF, "%v", err)
			assert.Equal(t, file.size, int64(n))
			assert.Equal(t, file.md5, fmt.Sprintf("%x", md5.Sum(buf)))

			total := int64(0)
			sparse_bytes := int64(0)
			for _, rng := range data.Ranges() {
				assert.Equal(t, total, rng.Offset)
				total += rng.Length
				if rng.IsSparse {
					sparse_bytes += rng.Length
				}
			}
			assert.Equal(t, file.size, total)
			assert.Equal(t, file.sparse_bytes, sparse_bytes)
		})
	}
}
