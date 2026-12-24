package summarizer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/konono/sokki/internal/localhttp"
)

const ollamaKeepAlive = "5m"

// NewOllamaProvider は起動済みの loopback Ollama (/api/chat) で要約する provider を作る。
func NewOllamaProvider(model, rawURL string, opts ...LocalOption) (*LocalProvider, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return nil, fmt.Errorf("Ollama 要約には --summary-model または summary.model が必要です")
	}
	u, err := localhttp.ParseLoopback(rawURL, false, "Ollama URL")
	if err != nil {
		return nil, err
	}
	o := applyLocalOptions(opts)
	b := &ollamaBackend{endpoint: u.String() + "/api/chat", model: model, client: localhttp.Client(o.clientTimeout())}
	return newLocalProvider("ollama", b, o), nil
}

type ollamaBackend struct {
	endpoint, model string
	client          *http.Client
}

func (b *ollamaBackend) label() string { return "Ollama" }
func (b *ollamaBackend) closeIdle()    { b.client.CloseIdleConnections() }

func (b *ollamaBackend) warm(ctx context.Context) error {
	_, err := b.chat(ctx, []map[string]string{}, nil)
	return err
}

func (b *ollamaBackend) summarize(ctx context.Context, prompt string, schema map[string]any) (string, error) {
	r, err := b.chat(ctx, []map[string]string{{"role": "user", "content": prompt}}, schema)
	if err != nil {
		return "", err
	}
	return r.Message.Content, nil
}

type ollamaReply struct {
	Model      string `json:"model"`
	Error      string `json:"error"`
	Done       *bool  `json:"done"`
	DoneReason string `json:"done_reason"`
	Message    struct {
		Content string `json:"content"`
	} `json:"message"`
	EvalCount int `json:"eval_count"`
}

// chat は schema が nil ならモデルの読み込みだけ (warm)、あれば要約を頼む。
func (b *ollamaBackend) chat(ctx context.Context, messages []map[string]string, schema map[string]any) (ollamaReply, error) {
	summary := schema != nil
	body := map[string]any{
		"model": b.model, "messages": messages, "stream": false, "think": false,
		"keep_alive": ollamaKeepAlive,
		"options":    map[string]any{"temperature": 0, "seed": 42, "num_ctx": 16384, "num_predict": localTokenCap},
	}
	if summary {
		body["format"] = schema
	}
	data, err := json.Marshal(body)
	if err != nil {
		return ollamaReply{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint, bytes.NewReader(data))
	if err != nil {
		return ollamaReply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return ollamaReply{}, fmt.Errorf("Ollama HTTP: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, localMaxResponse+1))
	if err != nil {
		return ollamaReply{}, fmt.Errorf("Ollama 応答読取: %w", err)
	}
	if len(raw) > localMaxResponse {
		return ollamaReply{}, fmt.Errorf("Ollama 応答が大きすぎます")
	}
	if resp.StatusCode != http.StatusOK {
		return ollamaReply{}, fmt.Errorf("Ollama HTTP %d: %s", resp.StatusCode, preview(raw))
	}
	var out ollamaReply
	if err := json.Unmarshal(raw, &out); err != nil {
		return ollamaReply{}, fmt.Errorf("Ollama 応答JSON: %w", err)
	}
	if out.Error != "" {
		return ollamaReply{}, fmt.Errorf("Ollama 応答エラー: %s", preview([]byte(out.Error)))
	}
	if out.Model != b.model {
		return ollamaReply{}, fmt.Errorf("Ollama 応答モデル %q (期待 %q)", out.Model, b.model)
	}
	if out.Done == nil || !*out.Done {
		return ollamaReply{}, fmt.Errorf("Ollama 応答が完了していません")
	}
	want := "load"
	if summary {
		want = "stop"
	}
	if out.DoneReason != want {
		return ollamaReply{}, fmt.Errorf("Ollama 完了理由 %q (期待 %q)", out.DoneReason, want)
	}
	if summary && out.EvalCount >= localTokenCap {
		return ollamaReply{}, fmt.Errorf("Ollama 出力が %d token 上限に達しました", localTokenCap)
	}
	return out, nil
}
