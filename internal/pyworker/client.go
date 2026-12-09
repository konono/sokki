// Package pyworker runs a local Python speech-recognition worker as a child
// process and talks to it with one JSON object per line over stdin/stdout.
//
// Protocol (shared by every worker script):
//   - startup: the worker prints {"kind":"ready"} or {"kind":"startup_error","error":...}
//   - request: {"id":N,"wav_base64":...} with a 16-kHz mono s16le WAV, N = 1, 2, ...
//   - reply:   {"id":N,"text":...} or {"id":N,"error":...}
package pyworker

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/konono/sokki/internal/proc"
	"github.com/konono/sokki/internal/whisper"
)

// Options は worker の起動設定。
type Options struct {
	Name           string   // メッセージ用の表示名 (例: "Cohere")
	Python         string   // 隔離 Python の絶対パス
	Source         []byte   // worker スクリプト本体 (python -c で渡す)
	Args           []string // スクリプトへの引数
	ReadyTimeout   time.Duration
	RequestTimeout time.Duration
}

// Client は起動済みの worker。Transcribe は 1 件ずつ直列に処理する。
type Client struct {
	name           string
	requestTimeout time.Duration
	mu             sync.Mutex
	terminate      func()
	stdin          io.WriteCloser
	stdout         *bufio.Reader
	stderr         *errorTail
	next           int
	closed         bool
}

type errorTail struct {
	mu   sync.Mutex
	text string
}

func (b *errorTail) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.text += string(p)
	if len(b.text) > 8192 {
		b.text = b.text[len(b.text)-8192:]
	}
	return len(p), nil
}
func (b *errorTail) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.text)
}

type response struct {
	Kind  string `json:"kind"`
	ID    int    `json:"id"`
	Text  string `json:"text"`
	Error string `json:"error"`
}

// Start は worker を起動し、ready を受け取るまで待つ。
func Start(ctx context.Context, opt Options) (*Client, error) {
	if opt.ReadyTimeout <= 0 || opt.RequestTimeout <= 0 {
		return nil, errors.New("pyworker: timeouts must be positive")
	}
	args := append([]string{"-u", "-c", string(opt.Source)}, opt.Args...)
	cmd := proc.Command(context.Background(), opt.Python, args...)
	// PYTHONUTF8: Windows の Python は標準入出力を ANSI コードページ (日本語版は cp932) で
	// 扱うため、JSON 行の日本語が壊れる。UTF-8 に固定する (macOS では既定と同じ)。
	cmd.Env = append(os.Environ(), "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "HF_DATASETS_OFFLINE=1",
		"PYTHONUTF8=1", "PYTHONIOENCODING=utf-8")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	tail := &errorTail{}
	cmd.Stderr = tail
	if err = cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s Python を起動できません: %w", opt.Name, err)
	}
	c := &Client{name: opt.Name, requestTimeout: opt.RequestTimeout, terminate: func() { proc.Terminate(cmd) }, stdin: in, stdout: bufio.NewReader(out), stderr: tail, next: 1}
	readyCtx, cancel := context.WithTimeout(ctx, opt.ReadyTimeout)
	defer cancel()
	msg, err := c.read(readyCtx)
	if err != nil || msg.Kind != "ready" || msg.Error != "" {
		_ = c.Close()
		return nil, fmt.Errorf("%s worker の準備に失敗しました: %v %s %s", opt.Name, err, msg.Error, tail.String())
	}
	return c, nil
}

func (c *Client) read(ctx context.Context) (response, error) {
	type outcome struct {
		value response
		err   error
	}
	ch := make(chan outcome, 1)
	go func() {
		line, err := c.stdout.ReadBytes('\n')
		if err != nil {
			ch <- outcome{err: err}
			return
		}
		if len(line) > 1<<20 {
			ch <- outcome{err: fmt.Errorf("%s worker response too large", c.name)}
			return
		}
		var value response
		err = json.Unmarshal(line, &value)
		ch <- outcome{value, err}
	}()
	select {
	case result := <-ch:
		return result.value, result.err
	case <-ctx.Done():
		return response{}, ctx.Err()
	}
}

// A worker can announce ready and then stop reading stdin. Large WAV requests
// exceed pipe capacity, so the write must observe the same deadline as read.
func (c *Client) write(ctx context.Context, data []byte) error {
	result := make(chan error, 1)
	go func() {
		_, err := c.stdin.Write(data)
		result <- err
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		c.terminate()
		_ = c.stdin.Close()
		return ctx.Err()
	}
}

func (c *Client) Transcribe(ctx context.Context, pcm []int16, sampleRate int) (string, error) {
	if sampleRate != 16000 {
		return "", fmt.Errorf("%s は 16 kHz PCM のみ対応します: %d", c.name, sampleRate)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return "", fmt.Errorf("%s worker は停止済みです", c.name)
	}
	requestCtx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel()
	if err := requestCtx.Err(); err != nil {
		return "", err
	}
	request := struct {
		ID  int    `json:"id"`
		WAV string `json:"wav_base64"`
	}{
		ID: c.next, WAV: base64.StdEncoding.EncodeToString(whisper.EncodeWAV(pcm, sampleRate))}
	data, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	if err = c.write(requestCtx, append(data, '\n')); err != nil {
		c.closed = true
		if requestCtx.Err() == nil {
			c.terminate()
		}
		return "", fmt.Errorf("%s worker への送信に失敗: %w", c.name, err)
	}
	msg, err := c.read(requestCtx)
	if err != nil {
		c.closed = true
		c.terminate()
		return "", fmt.Errorf("%s worker からの応答に失敗: %w (%s)", c.name, err, c.stderr.String())
	}
	if msg.ID != c.next {
		c.closed = true
		c.terminate()
		return "", fmt.Errorf("%s worker の応答番号が一致しません", c.name)
	}
	c.next++
	if msg.Error != "" {
		return "", fmt.Errorf("%s 推論に失敗: %s", c.name, msg.Error)
	}
	return msg.Text, nil
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	_ = c.stdin.Close()
	c.terminate()
	return nil
}
