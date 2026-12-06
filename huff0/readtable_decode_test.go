package huff0

import (
	"bytes"
	"math/rand"
	"testing"
)

func TestReadTableDecodeMatchesReadTable(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for _, tl := range []uint8{5, 6, 7, 8, 9, 10, 11} {
		// Generate skewed input with varying symbol counts.
		src := make([]byte, 4096)
		nSyms := min(1<<tl, 200)
		for i := range src {
			r := rng.Intn(nSyms)
			if rng.Intn(3) == 0 {
				r = r & 7
			}
			src[i] = byte(r)
		}

		enc := &Scratch{TableLog: tl}
		comp4, _, err := Compress4X(src, enc)
		if err != nil {
			t.Fatalf("tl=%d Compress4X: %v", tl, err)
		}
		comp1, _, err := Compress1X(src[:512], &Scratch{TableLog: tl})
		if err != nil {
			t.Fatalf("tl=%d Compress1X: %v", tl, err)
		}

		sFull, remFull, err := ReadTable(comp4, nil)
		if err != nil {
			t.Fatalf("tl=%d ReadTable: %v", tl, err)
		}
		sDec, remDec, err := ReadTableDecode(comp4, nil)
		if err != nil {
			t.Fatalf("tl=%d ReadTableDecode: %v", tl, err)
		}
		if len(remFull) != len(remDec) {
			t.Fatalf("tl=%d remain len mismatch: %d vs %d", tl, len(remFull), len(remDec))
		}
		if sDec.prevTable != nil {
			t.Fatalf("tl=%d ReadTableDecode unexpectedly built prevTable", tl)
		}
		if sDec.actualTableLog != sFull.actualTableLog {
			t.Fatalf("tl=%d actualTableLog mismatch: %d vs %d", tl, sDec.actualTableLog, sFull.actualTableLog)
		}
		active := 1 << sFull.actualTableLog
		for i := range active {
			if sDec.dt.single[i] != sFull.dt.single[i] {
				t.Fatalf("tl=%d dt.single[%d] mismatch: %v vs %v", tl, i, sDec.dt.single[i], sFull.dt.single[i])
			}
		}

		out4, err := sDec.Decoder().Decompress4X(make([]byte, 0, len(src)), remDec)
		if err != nil {
			t.Fatalf("tl=%d Decompress4X: %v", tl, err)
		}
		if !bytes.Equal(out4, src) {
			t.Fatalf("tl=%d Decompress4X content mismatch", tl)
		}

		// Reuse sDec for 1X decode.
		sDec, rem1, err := ReadTableDecode(comp1, sDec)
		if err != nil {
			t.Fatalf("tl=%d ReadTableDecode(1X): %v", tl, err)
		}
		out1, err := sDec.Decoder().Decompress1X(make([]byte, 0, 512), rem1)
		if err != nil {
			t.Fatalf("tl=%d Decompress1X: %v", tl, err)
		}
		if !bytes.Equal(out1, src[:512]) {
			t.Fatalf("tl=%d Decompress1X content mismatch", tl)
		}
	}
}
