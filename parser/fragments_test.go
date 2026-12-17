package parser_test

import "testing"

// test_data/fragmented.ntfs.gz is a 64 MiB volume built with ntfs-3g on
// which /frag.bin (28,672,000 bytes) is allocated in ~6000 one-cluster
// runs, so its $DATA attribute is spread over 27 MFT records through
// $ATTRIBUTE_LIST. The whole chain must be followed: with the old cap
// of 21 fragments the mapping stopped at byte 23,773,184 and the rest
// of the file was reported as sparse.
func TestDataSplitOverManyMFTRecords(t *testing.T) {
	checkWholeFile(t, openGzipImage(t, "fragmented.ntfs.gz"), "/frag.bin",
		28672000, "768f0d2c50a31346c45990dd4e8dca36")
}
