// Package reazon は ReazonSpeech k2 Zipformer (sherpa-onnx) で日本語を認識する。
//
// sherpa-onnx は cgo と同梱の dylib を使うため、`-tags sherpa` を付けて
// ビルドしたときだけ有効になる。既定のビルド (CGO_ENABLED=0 の配布版) では
// Start がビルド方法を案内するエラーを返す。
package reazon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// ErrNotBuilt は sherpa-onnx なしでビルドしたバイナリで選んだときのエラー。
var ErrNotBuilt = errors.New("この sokki は ReazonSpeech (sherpa-onnx) なしでビルドされています\n" +
	"対処: make build-sherpa (go build -tags sherpa) でビルドしたバイナリを使ってください")

// Options は Start の設定。
type Options struct {
	// ModelDir は sherpa-onnx 形式の ReazonSpeech モデルディレクトリ
	// (例: sherpa-onnx-zipformer-ja-en-reazonspeech-2025-01-17)。
	ModelDir string
	Threads  int
}

// ModelFiles は ModelDir 内の認識器ファイル。
type ModelFiles struct {
	Encoder, Decoder, Joiner, Tokens string
}

// FindModel は ModelDir から int8 量子化の encoder/decoder/joiner と tokens.txt を探す。
func FindModel(dir string) (ModelFiles, error) {
	if !filepath.IsAbs(dir) {
		return ModelFiles{}, fmt.Errorf("ReazonSpeech モデルは絶対パスで指定してください: %s", dir)
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return ModelFiles{}, fmt.Errorf("ReazonSpeech モデルディレクトリが見つかりません: %s", dir)
	}
	one := func(pattern string) (string, error) {
		matches, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			return "", err
		}
		sort.Strings(matches)
		if len(matches) != 1 {
			return "", fmt.Errorf("ReazonSpeech モデルに %s がちょうど 1 つ必要です (%d 個): %s", pattern, len(matches), dir)
		}
		return matches[0], nil
	}
	var f ModelFiles
	for _, x := range []struct {
		dst     *string
		pattern string
	}{
		{&f.Encoder, "encoder-*.int8.onnx"},
		{&f.Decoder, "decoder-*.int8.onnx"},
		{&f.Joiner, "joiner-*.int8.onnx"},
		{&f.Tokens, "tokens.txt"},
	} {
		if *x.dst, err = one(x.pattern); err != nil {
			return ModelFiles{}, err
		}
	}
	return f, nil
}
