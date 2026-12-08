// Package cohere runs a local, explicitly configured Cohere Transcribe 2 Python worker.
package cohere

import (
	"context"
	_ "embed"
	"time"

	"github.com/konono/sokki/internal/pyworker"
)

//go:embed worker.py
var workerSource []byte

// Options は Cohere worker の起動設定。
type Options struct {
	Python    string // 隔離 Python の絶対パス
	ModelPath string // ローカルのモデルディレクトリ (絶対パス)
	Language  string // ja / en
}

// Start は Cohere worker を起動する。
//
// 2B モデルの読込と MPS の初回コンパイルに時間がかかるため、準備の待ち時間は長めにする。
// whole 確定では長い区間をまとめて送るので、1 件あたりの待ち時間も Qwen より長くする。
func Start(ctx context.Context, opt Options) (*pyworker.Client, error) {
	return pyworker.Start(ctx, pyworker.Options{
		Name: "Cohere", Python: opt.Python, Source: workerSource,
		Args:         []string{opt.ModelPath, opt.Language},
		ReadyTimeout: 300 * time.Second, RequestTimeout: 180 * time.Second,
	})
}
