package parser_test

import (
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"encoding/hex"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"www.velocidex.com/golang/go-ntfs/parser"
)

// openGzipImage loads a gzip compressed NTFS volume from test_data into
// memory and returns a parser context over it.
func openGzipImage(t *testing.T, name string) *parser.NTFSContext {
	fd, err := os.Open("test_data/" + name)
	require.NoError(t, err)
	defer fd.Close()

	gz, err := gzip.NewReader(fd)
	require.NoError(t, err)

	image, err := io.ReadAll(gz)
	require.NoError(t, err)

	ntfs_ctx, err := parser.GetNTFSContext(bytes.NewReader(image), 0, parser.GetDefaultOptions())
	require.NoError(t, err)
	return ntfs_ctx
}

// checkWholeFile asserts that Ranges() covers the file contiguously
// with no sparse entries and that ReadAt returns the expected content.
func checkWholeFile(t *testing.T, ntfs_ctx *parser.NTFSContext,
	path string, size int64, expected_md5 string) {
	data, err := parser.GetDataForPath(ntfs_ctx, path)
	require.NoError(t, err)

	total := int64(0)
	for _, rng := range data.Ranges() {
		assert.False(t, rng.IsSparse, "%v: sparse range at %v", path, rng.Offset)
		assert.Equal(t, total, rng.Offset, "%v: gap before range", path)
		total += rng.Length
	}
	assert.Equal(t, size, total, "%v: ranges do not cover the file", path)

	hash := md5.New()
	buf := make([]byte, 1024*1024)
	for off := int64(0); off < size; {
		n, err := data.ReadAt(buf, off)
		require.True(t, n > 0, "%v: short read at %v: %v", path, off, err)
		hash.Write(buf[:n])
		off += int64(n)
	}
	assert.Equal(t, expected_md5, hex.EncodeToString(hash.Sum(nil)), path)
}
