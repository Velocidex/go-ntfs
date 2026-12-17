package parser_test

import "testing"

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
