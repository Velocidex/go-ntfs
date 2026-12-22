package parser

import (
	"errors"
	"testing"
)

func TestXpressHuffmanDecompressInvalidSize(t *testing.T) {
	var valid []byte
	for _, v := range xpressVectors {
		if v.huff {
			valid = v.data
			break
		}
	}
	if valid == nil {
		t.Fatal("no Huffman vector found")
	}

	if _, err := XpressHuffmanDecompress(valid, -1); !errors.Is(err, corruptStreamError) {
		t.Fatalf("decompressed_size=-1: got err=%v, want %v", err, corruptStreamError)
	}
	if _, err := XpressHuffmanDecompress(valid, MAX_DECOMPRESSED_FILE+1); !errors.Is(err, compressionTooLarge) {
		t.Fatalf("decompressed_size=MAX_DECOMPRESSED_FILE+1: got err=%v, want %v", err, compressionTooLarge)
	}
}
