package app

import (
	"context"

	"github.com/konono/sokki/internal/cohere"
	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/qwen"
	"github.com/konono/sokki/internal/whisper"
)

// Transcriber は認識 backend の共通インターフェース。
type Transcriber = transcriber

// StartBackend は cfg.Backend に応じたローカルの認識 backend を用意する。
// `sokki eval` からも同じ経路で backend を起動するために公開している。
func StartBackend(ctx context.Context, cfg config.Config, modelPath string) (Transcriber, error) {
	return startBackend(ctx, cfg, modelPath)
}

// startBackend はローカルの認識 backend を用意する。
func startBackend(ctx context.Context, cfg config.Config, modelPath string) (transcriber, error) {
	switch cfg.Backend {
	case config.BackendQwen:
		c, err := qwen.Start(ctx, qwen.Options{Python: cfg.QwenPython, ModelPath: modelPath})
		if err != nil {
			return nil, err // 型付き nil を interface に詰めない
		}
		return c, nil
	case config.BackendCohere:
		c, err := cohere.Start(ctx, cohere.Options{Python: cfg.CoherePython, ModelPath: modelPath, Language: cfg.Language})
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	return whisper.Start(ctx, whisper.Options{
		ServerBin: cfg.ServerBin,
		ModelPath: modelPath,
		Language:  cfg.Language,
		Threads:   cfg.Threads,
		Prompt:    cfg.InitialPrompt,
		ServerURL: cfg.ServerURL,
	})
}
