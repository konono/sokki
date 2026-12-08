//go:build !sherpa

package reazon

import "context"

// Available は sherpa-onnx 付きでビルドされているか。
const Available = false

// Client は sherpa タグ無しビルドでの代替。生成されることはない。
type Client struct{}

// Start は常に ErrNotBuilt を返す。
func Start(context.Context, Options) (*Client, error) { return nil, ErrNotBuilt }

// Transcribe は使われない。
func (*Client) Transcribe(context.Context, []int16, int) (string, error) { return "", ErrNotBuilt }

// Close は何もしない。
func (*Client) Close() error { return nil }
