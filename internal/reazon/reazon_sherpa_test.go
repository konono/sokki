//go:build sherpa

package reazon

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 実モデルでの結合テスト。SOKKI_REAZON_MODEL にモデルディレクトリを指定したときだけ走る。
//
//	SOKKI_REAZON_MODEL=/abs/sherpa-onnx-zipformer-ja-en-reazonspeech-2025-01-17 make test-sherpa
func TestIntegrationTranscribeBundledSample(t *testing.T) {
	dir := os.Getenv("SOKKI_REAZON_MODEL")
	if dir == "" {
		t.Skip("SOKKI_REAZON_MODEL not set")
	}
	// 同梱サンプルのうち 16 kHz mono なのは test_en_1.wav だけ (ja-en モデルなので英語も認識する)。
	wav := filepath.Join(dir, "test_wavs", "test_en_1.wav")
	if _, err := os.Stat(wav); err != nil {
		t.Skip("model has no test_wavs/test_en_1.wav")
	}
	pcm := readPCM16(t, wav)
	c, err := Start(context.Background(), Options{ModelDir: dir, Threads: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	text, err := c.Transcribe(context.Background(), pcm, 16000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToUpper(text), "TRANSFORMER") {
		t.Fatalf("unexpected transcript for %s: %q", wav, text)
	}
	if got, err := c.Transcribe(context.Background(), nil, 16000); err != nil || got != "" {
		t.Fatalf("empty input = %q, %v", got, err)
	}
	if _, err := c.Transcribe(context.Background(), pcm, 8000); err == nil {
		t.Fatal("non-16k input must be rejected")
	}
	_ = c.Close()
	if _, err := c.Transcribe(context.Background(), pcm, 16000); err == nil {
		t.Fatal("transcribe after close must fail")
	}
}

// readPCM16 は 16 kHz mono s16le の PCM WAV からサンプルを取り出す。
// fmt チャンクで形式を確認し、data チャンクを探す。
func readPCM16(t *testing.T, path string) []int16 {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Fatalf("not a WAV: %s", path)
	}
	for off := 12; off+8 <= len(b); {
		id, size := string(b[off:off+4]), int(binary.LittleEndian.Uint32(b[off+4:off+8]))
		body := off + 8
		if id == "fmt " && body+16 <= len(b) {
			ch := binary.LittleEndian.Uint16(b[body+2:])
			rate := binary.LittleEndian.Uint32(b[body+4:])
			bits := binary.LittleEndian.Uint16(b[body+14:])
			if ch != 1 || rate != 16000 || bits != 16 {
				t.Fatalf("%s: want 16 kHz mono s16, got ch=%d rate=%d bits=%d", path, ch, rate, bits)
			}
		}
		if id == "data" {
			end := min(body+size, len(b))
			pcm := make([]int16, (end-body)/2)
			for i := range pcm {
				pcm[i] = int16(binary.LittleEndian.Uint16(b[body+2*i:]))
			}
			return pcm
		}
		off = body + size + size%2
	}
	t.Fatalf("no data chunk: %s", path)
	return nil
}
