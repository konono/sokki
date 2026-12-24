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

// NewOMLXProvider は起動済みの OpenAI 互換サーバー (oMLX など、loopback のみ) の
// {baseURL}/chat/completions で要約する provider を作る。思考 (reasoning) は無効にし、
// 会議ボードの JSON の形を構造化出力で指定する。
func NewOMLXProvider(model, baseURL string, opts ...LocalOption) (*LocalProvider, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return nil, fmt.Errorf("oMLX 要約にはモデル ID が必要です (llm.model か --llm-model で指定。/v1/models の id)")
	}
	if strings.TrimSpace(baseURL) == "" {
		return nil, fmt.Errorf("oMLX 要約には起動済みサーバーの URL が必要です (llm.base_url か --llm-base-url。例: http://127.0.0.1:8000/v1)")
	}
	u, err := localhttp.ParseLoopback(baseURL, true, "oMLX URL")
	if err != nil {
		return nil, err
	}
	o := applyLocalOptions(opts)
	b := &openAIBackend{
		endpoint: strings.TrimRight(u.String(), "/") + "/chat/completions",
		model:    model, client: localhttp.Client(o.clientTimeout()),
	}
	return newLocalProvider("omlx", b, o), nil
}

type openAIBackend struct {
	endpoint, model string
	client          *http.Client
}

func (b *openAIBackend) label() string { return "oMLX" }
func (b *openAIBackend) closeIdle()    { b.client.CloseIdleConnections() }

type openAIReply struct {
	Error   json.RawMessage `json:"error"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

// warm は 1 token だけ生成させてモデルを読み込ませる。上限で止まるのが正常。
func (b *openAIBackend) warm(ctx context.Context) error {
	_, err := b.chat(ctx, "OK", 1, nil)
	return err
}

func (b *openAIBackend) summarize(ctx context.Context, prompt string, schema map[string]any) (string, error) {
	return b.chat(ctx, prompt, localTokenCap, schema)
}

// chat は schema が nil ならモデルの読み込みだけ (warm)、あれば要約を頼む。
func (b *openAIBackend) chat(ctx context.Context, prompt string, maxTokens int, schema map[string]any) (string, error) {
	summary := schema != nil
	body := map[string]any{
		"model":    b.model,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
		"stream":   false, "temperature": 0, "seed": 42, "max_tokens": maxTokens,
		// oMLX は reasoning_effort "none" と chat_template_kwargs の両方で思考を止められる。
		"reasoning_effort":     "none",
		"chat_template_kwargs": map[string]any{"enable_thinking": false},
	}
	if summary {
		body["response_format"] = map[string]any{
			"type":        "json_schema",
			"json_schema": map[string]any{"name": "meeting_board", "strict": true, "schema": schema},
		}
	}
	data, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("oMLX HTTP: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, localMaxResponse+1))
	if err != nil {
		return "", fmt.Errorf("oMLX 応答読取: %w", err)
	}
	if len(raw) > localMaxResponse {
		return "", fmt.Errorf("oMLX 応答が大きすぎます")
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("oMLX HTTP %d: %s", resp.StatusCode, preview(raw))
	}
	var out openAIReply
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("oMLX 応答JSON: %w", err)
	}
	if len(out.Error) != 0 && string(out.Error) != "null" {
		return "", fmt.Errorf("oMLX 応答エラー: %s", preview(out.Error))
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("oMLX 応答に choices がありません")
	}
	c := out.Choices[0]
	if !summary {
		if c.FinishReason != "length" && c.FinishReason != "stop" {
			return "", fmt.Errorf("oMLX 完了理由 %q", c.FinishReason)
		}
		return "", nil
	}
	switch c.FinishReason {
	case "stop":
	case "length":
		return "", fmt.Errorf("oMLX 出力が %d token 上限に達しました", localTokenCap)
	default:
		return "", fmt.Errorf("oMLX 完了理由 %q (期待 \"stop\")", c.FinishReason)
	}
	return c.Message.Content, nil
}
