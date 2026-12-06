package zstd

import (
	"bytes"
	"slices"
	"testing"
)

func TestDictDecodeSyncAsmEdgeCases(t *testing.T) {
	// Build a deterministic 32 KiB raw dictionary with distinct patterns at start, middle, and end.
	dictContent := make([]byte, 32768)
	for i := range dictContent {
		dictContent[i] = byte((i*31 + 17) & 0xff)
	}
	// Put a distinctive suffix at the very end of the dictionary to trigger dict->out boundary matches.
	copy(dictContent[len(dictContent)-64:], bytes.Repeat([]byte("DICT_END_MARKER_"), 4))
	const dictID = 777

	enc, err := NewWriter(nil, WithEncoderDictRaw(dictID, dictContent), WithEncoderLevel(SpeedBestCompression))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()

	dec1, err := NewReader(nil, WithDecoderDictRaw(dictID, dictContent), WithDecoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer dec1.Close()

	dec4, err := NewReader(nil, WithDecoderDictRaw(dictID, dictContent), WithDecoderConcurrency(4))
	if err != nil {
		t.Fatal(err)
	}
	defer dec4.Close()

	// Construct inputs that hit:
	// 1) dict-only matches of lengths 3, 4, 7, 8, 15, 16, 32, 100 from far offsets (> windowSize)
	// 2) dict->out spanning matches (tail of dict immediately followed by start of output)
	// 3) overlapping matches right after dict->out boundary
	// 4) multi-block frames (> 128 KiB) with dict + history + out
	cases := []struct {
		name string
		data []byte
	}{
		{
			name: "dict_tail_to_out_span_short",
			data: append(
				append([]byte(nil), dictContent[len(dictContent)-3:]...),
				append(bytes.Repeat([]byte("DICT_END_MARKER_"), 2), []byte("tail_extra_12345")...)...,
			),
		},
		{
			name: "dict_tail_to_out_span_overlap",
			data: slices.Concat(
				dictContent[len(dictContent)-1:],
				dictContent[len(dictContent)-1:],
				dictContent[len(dictContent)-2:],
				dictContent[len(dictContent)-5:],
				dictContent[len(dictContent)-16:],
				dictContent[len(dictContent)-64:],
				bytes.Repeat(dictContent[len(dictContent)-16:], 8),
			),
		},
		{
			name: "dict_far_offsets_small_frame",
			data: slices.Concat(
				dictContent[0:3], []byte("A"),
				dictContent[100:104], []byte("BB"),
				dictContent[1000:1007], []byte("CCC"),
				dictContent[5000:5008], []byte("DDDD"),
				dictContent[10000:10015], []byte("EEEEE"),
				dictContent[15000:15016], []byte("FFFFFF"),
				dictContent[20000:20033], []byte("GGGGGGG"),
				dictContent[30000:30120], []byte("HHHHHHHH"),
			),
		},
		{
			name: "multi_block_dict_and_history",
			data: slices.Concat(
				bytes.Repeat(dictContent[len(dictContent)-256:], 200), // 51.2 KiB
				bytes.Repeat(dictContent[0:512], 200),                 // 102.4 KiB
				bytes.Repeat(dictContent[16000:16128], 400),           // 51.2 KiB
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			comp := enc.EncodeAll(tc.data, nil)

			// 1. Fresh dst (unsafe/fast path when over-alloc slack exists)
			got, err := dec1.DecodeAll(comp, nil)
			if err != nil {
				t.Fatalf("DecodeAll(nil): %v", err)
			}
			if !bytes.Equal(got, tc.data) {
				t.Fatalf("DecodeAll(nil) mismatch: got %d bytes, want %d", len(got), len(tc.data))
			}

			// 2. Exact-cap dst (forces safeMem=true path!)
			exactDst := make([]byte, 0, len(tc.data))
			gotExact, err := dec1.DecodeAll(comp, exactDst)
			if err != nil {
				t.Fatalf("DecodeAll(exactCap): %v", err)
			}
			if !bytes.Equal(gotExact, tc.data) {
				t.Fatalf("DecodeAll(exactCap) mismatch")
			}

			// 3. Non-empty prefix dst (forces ignoreBuffer > 0 path!)
			prefix := []byte("PREFIX_BYTES_")
			prefDst := make([]byte, len(prefix), len(prefix)+len(tc.data)+64)
			copy(prefDst, prefix)
			gotPref, err := dec4.DecodeAll(comp, prefDst)
			if err != nil {
				t.Fatalf("DecodeAll(prefix): %v", err)
			}
			if !bytes.Equal(gotPref[:len(prefix)], prefix) || !bytes.Equal(gotPref[len(prefix):], tc.data) {
				t.Fatalf("DecodeAll(prefix) mismatch")
			}

			// 4. Streaming Reader (sync concurrency=1)
			if err := dec1.Reset(bytes.NewReader(comp)); err != nil {
				t.Fatalf("Reset: %v", err)
			}
			var streamOut bytes.Buffer
			if _, err := dec1.WriteTo(&streamOut); err != nil {
				t.Fatalf("WriteTo: %v", err)
			}
			if !bytes.Equal(streamOut.Bytes(), tc.data) {
				t.Fatalf("stream decode mismatch")
			}
		})
	}
}
