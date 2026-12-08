//go:build sherpa

package reazon

import (
	"context"
	"errors"
	"fmt"
	"sync"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-macos/v2"
)

// Available は sherpa-onnx 付きでビルドされているか。
const Available = true

// Client は sherpa-onnx の OfflineRecognizer を保持する。
type Client struct {
	mu         sync.Mutex
	recognizer *sherpa.OfflineRecognizer
}

// Start はモデルを読み込む。音声は外部へ送らず、このプロセス内で推論する。
func Start(_ context.Context, opt Options) (*Client, error) {
	files, err := FindModel(opt.ModelDir)
	if err != nil {
		return nil, err
	}
	threads := opt.Threads
	if threads <= 0 {
		threads = 4
	}
	cfg := sherpa.OfflineRecognizerConfig{}
	cfg.FeatConfig.SampleRate = 16000
	cfg.FeatConfig.FeatureDim = 80
	cfg.ModelConfig.Transducer.Encoder = files.Encoder
	cfg.ModelConfig.Transducer.Decoder = files.Decoder
	cfg.ModelConfig.Transducer.Joiner = files.Joiner
	cfg.ModelConfig.Tokens = files.Tokens
	cfg.ModelConfig.NumThreads = threads
	cfg.ModelConfig.Provider = "cpu"
	cfg.ModelConfig.ModelType = "transducer"
	cfg.DecodingMethod = "modified_beam_search"
	cfg.MaxActivePaths = 4
	r := sherpa.NewOfflineRecognizer(&cfg)
	if r == nil {
		return nil, fmt.Errorf("ReazonSpeech モデルを読み込めません: %s", opt.ModelDir)
	}
	return &Client{recognizer: r}, nil
}

// Transcribe は 16 kHz mono の PCM を認識する。
//
// sherpa-onnx の推論は C 側で同期的に走るため、ctx は開始前にだけ確認する。
func (c *Client) Transcribe(ctx context.Context, pcm []int16, sampleRate int) (string, error) {
	if sampleRate != 16000 {
		return "", fmt.Errorf("ReazonSpeech は 16 kHz PCM のみ対応します: %d", sampleRate)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(pcm) == 0 {
		return "", nil
	}
	samples := make([]float32, len(pcm))
	for i, v := range pcm {
		samples[i] = float32(v) / 32768
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.recognizer == nil {
		return "", errors.New("ReazonSpeech は停止済みです")
	}
	stream := sherpa.NewOfflineStream(c.recognizer)
	defer sherpa.DeleteOfflineStream(stream)
	stream.AcceptWaveform(sampleRate, samples)
	c.recognizer.Decode(stream)
	return stream.GetResult().Text, nil
}

// Close はモデルを解放する。
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.recognizer != nil {
		sherpa.DeleteOfflineRecognizer(c.recognizer)
		c.recognizer = nil
	}
	return nil
}
