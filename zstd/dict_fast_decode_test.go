package zstd

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func buildTestDictForFastDecode(t *testing.T) ([]byte, [][]byte) {
	t.Helper()
	rng := rand.New(rand.NewSource(12345))
	samples := make([][]byte, 48)
	var hist bytes.Buffer
	for i := range samples {
		var buf bytes.Buffer
		for j := 0; j < 20; j++ {
			fmt.Fprintf(&buf, `{"id":%d,"kind":"post","user":"user_%03d","lang":"en","text":"hello world dict fast decode test payload %d"}`+"\n",
				i*100+j, rng.Intn(50), rng.Intn(1000))
		}
		samples[i] = buf.Bytes()
		if hist.Len() < 16384 {
			hist.Write(samples[i][:min(512, len(samples[i]))])
		}
	}
	dictBytes, err := BuildDict(BuildDictOptions{
		ID:       4242,
		Contents: samples,
		History:  hist.Bytes(),
		Level:    SpeedDefault,
	})
	if err != nil {
		t.Fatalf("BuildDict: %v", err)
	}
	return dictBytes, samples
}

func TestWithDictFastDecodeRoundTripAndCLI(t *testing.T) {
	dictBytes, samples := buildTestDictForFastDecode(t)

	enc, err := NewWriter(nil,
		WithEncoderDict(dictBytes),
		WithEncoderLevel(SpeedDefault),
		WithDictFastDecode(true),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()

	dec1, err := NewReader(nil, WithDecoderDicts(dictBytes), WithDecoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer dec1.Close()

	dec4, err := NewReader(nil, WithDecoderDicts(dictBytes), WithDecoderConcurrency(4))
	if err != nil {
		t.Fatal(err)
	}
	defer dec4.Close()

	// Build varied test payloads:
	// 1. Small 1 KiB frame
	// 2. Medium 4 KiB frame
	// 3. Input with bytes absent from dictionary Huffman table (0xff, 0x00, 0x80)
	// 4. Multi-block 200 KiB frame
	absentBytes := append([]byte(nil), samples[0]...)
	absentBytes = append(absentBytes, 0x00, 0x01, 0xfe, 0xff, 0x80, 0x81)
	multiBlock := bytes.Repeat(samples[1], 100)

	cases := []struct {
		name string
		data []byte
	}{
		{"small_1k", samples[0][:1024]},
		{"medium_2k", samples[0]},
		{"absent_bytes", absentBytes},
		{"multi_block", multiBlock},
	}

	zstdBin, _ := exec.LookPath("zstd")
	var dictPath string
	if zstdBin != "" {
		dir := t.TempDir()
		dictPath = filepath.Join(dir, "test.dict")
		if err := os.WriteFile(dictPath, dictBytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			comp := enc.EncodeAll(tc.data, nil)

			// Verify DecodeAll (concurrency=1 and concurrency=4)
			for _, dec := range []*Decoder{dec1, dec4} {
				got, err := dec.DecodeAll(comp, nil)
				if err != nil {
					t.Fatalf("DecodeAll: %v", err)
				}
				if !bytes.Equal(got, tc.data) {
					t.Fatalf("DecodeAll mismatch: got %d bytes, want %d", len(got), len(tc.data))
				}
			}

			// Verify streaming Writer + Reader
			var streamComp bytes.Buffer
			enc.Reset(&streamComp)
			if _, err := enc.Write(tc.data); err != nil {
				t.Fatalf("Write: %v", err)
			}
			if err := enc.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			gotStream, err := dec1.DecodeAll(streamComp.Bytes(), nil)
			if err != nil {
				t.Fatalf("DecodeAll(stream): %v", err)
			}
			if !bytes.Equal(gotStream, tc.data) {
				t.Fatalf("stream round-trip mismatch")
			}

			// Verify reference zstd CLI bit-for-bit wire compatibility if available.
			if zstdBin != "" {
				cmd := exec.Command(zstdBin, "-d", "-c", "-D", dictPath)
				cmd.Stdin = bytes.NewReader(comp)
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("reference zstd CLI failed on %s: %v", tc.name, err)
				}
				if !bytes.Equal(out, tc.data) {
					t.Fatalf("reference zstd CLI output mismatch on %s", tc.name)
				}
			}
		})
	}
}

func TestWithDictFastDecodeRawDictAndReset(t *testing.T) {
	rawDict := bytes.Repeat([]byte("raw_dictionary_content_0123456789_"), 100)
	enc, err := NewWriter(nil, WithEncoderDictRaw(999, rawDict), WithDictFastDecode(true))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()

	dec, err := NewReader(nil, WithDecoderDictRaw(999, rawDict), WithDecoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()

	payload := bytes.Repeat([]byte("raw_dictionary_content_0123456789_extra_payload_"), 40)
	comp := enc.EncodeAll(payload, nil)
	got, err := dec.DecodeAll(comp, nil)
	if err != nil {
		t.Fatalf("DecodeAll(rawDict): %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("rawDict mismatch")
	}

	// Verify ResetWithOptions toggling
	if err := enc.ResetWithOptions(nil, WithDictFastDecode(false)); err != nil {
		t.Fatalf("ResetWithOptions(false): %v", err)
	}
	comp2 := enc.EncodeAll(payload, nil)
	got2, err := dec.DecodeAll(comp2, nil)
	if err != nil || !bytes.Equal(got2, payload) {
		t.Fatalf("after ResetWithOptions(false): err=%v match=%v", err, bytes.Equal(got2, payload))
	}
}
