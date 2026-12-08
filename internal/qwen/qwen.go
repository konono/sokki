// Package qwen runs a local, explicitly configured Qwen3-ASR Python worker.
package qwen

import (
	"context"
	_ "embed"
	"time"

	"github.com/konono/sokki/internal/pyworker"
)

//go:embed worker.py
var workerSource []byte

type Options struct {
	Python    string
	ModelPath string
}

// Start は Qwen worker を起動する。
func Start(ctx context.Context, opt Options) (*pyworker.Client, error) {
	return pyworker.Start(ctx, pyworker.Options{
		Name: "Qwen", Python: opt.Python, Source: workerSource, Args: []string{opt.ModelPath},
		ReadyTimeout: 120 * time.Second, RequestTimeout: 90 * time.Second,
	})
}
