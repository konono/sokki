package summarizer

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	localStartupLimit    = 120 * time.Second
	localRequestLimit    = 60 * time.Second
	localRefreshInterval = 4 * time.Minute
	localTokenCap        = 4096
	localMaxResponse     = 4 << 20
)

// localBackend は 1 種類のローカル LLM サーバーとの通信だけを担う。
// 準備・保持更新・停止の手順は LocalProvider が共通で持つ。
type localBackend interface {
	// label は表示とエラーに使う名前 (Ollama / oMLX)。
	label() string
	// warm はモデルを読み込ませる (起動時と保持更新で呼ぶ)。
	warm(ctx context.Context) error
	// summarize はプロンプトを送り、モデルの本文 (JSON 文字列) を返す。
	// schema は構造化出力に渡す応答の形。
	summarize(ctx context.Context, prompt string, schema map[string]any) (string, error)
	closeIdle()
}

// LocalProvider は起動済みのローカル LLM サーバー (Ollama・oMLX) で要約する。
// 生成時に I/O はせず、モデルの準備と保持更新はバックグラウンドで行う。
type LocalProvider struct {
	name    string
	backend localBackend

	mu             sync.Mutex
	requestMu      sync.Mutex
	state          string // loading, ready, failed
	err            error
	closed         bool
	readyDone      chan struct{}
	readyOnce      sync.Once
	backgroundDone chan struct{}
	stopBackground context.CancelFunc
	stopPreload    context.CancelFunc
	// finalLimit は最終要約 (Input.Final) 1 回の上限。会議中の更新は localRequestLimit。
	finalLimit time.Duration
}

// LocalOption は LocalProvider の作成時の設定。
type LocalOption func(*localOptions)

type localOptions struct{ finalLimit time.Duration }

// WithFinalLimit は最終要約 1 回の上限を d にする (0 以下なら既定の localRequestLimit)。
// 会議中の更新は従来どおり localRequestLimit で打ち切るので、遅いモデルを
// 最終要約だけに使える。
func WithFinalLimit(d time.Duration) LocalOption {
	return func(o *localOptions) { o.finalLimit = d }
}

func applyLocalOptions(opts []LocalOption) localOptions {
	var o localOptions
	for _, f := range opts {
		f(&o)
	}
	if o.finalLimit <= 0 {
		o.finalLimit = localRequestLimit
	}
	return o
}

// clientTimeout は HTTP クライアントの上限 (起動待ちと最終要約の長いほう)。
func (o localOptions) clientTimeout() time.Duration {
	if o.finalLimit > localStartupLimit {
		return o.finalLimit
	}
	return localStartupLimit
}

func newLocalProvider(name string, b localBackend, o localOptions) *LocalProvider {
	ctx, cancel := context.WithCancel(context.Background())
	preloadCtx, cancelPreload := context.WithTimeout(ctx, localStartupLimit)
	p := &LocalProvider{
		name: name, backend: b, state: "loading",
		readyDone: make(chan struct{}), backgroundDone: make(chan struct{}),
		stopBackground: cancel, stopPreload: cancelPreload,
		finalLimit: o.finalLimit,
	}
	go p.background(ctx, preloadCtx)
	return p
}

func (p *LocalProvider) Name() string { return p.name }

func (p *LocalProvider) Readiness() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state, p.err
}

func (p *LocalProvider) ReadyDone() <-chan struct{} { return p.readyDone }

func (p *LocalProvider) finishPreload(err error) {
	p.mu.Lock()
	if p.state == "loading" {
		if err != nil {
			p.state, p.err = "failed", fmt.Errorf("%s 準備失敗: %w", p.backend.label(), err)
		} else {
			p.state = "ready"
		}
		p.readyOnce.Do(func() { close(p.readyDone) })
	}
	p.mu.Unlock()
}

func (p *LocalProvider) warm(ctx context.Context) error {
	// A refresh never competes with a summary on the same client.
	p.requestMu.Lock()
	defer p.requestMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.backend.warm(ctx)
}

func (p *LocalProvider) background(ctx, preloadCtx context.Context) {
	defer close(p.backgroundDone)
	defer p.stopPreload()
	err := p.warm(preloadCtx)
	p.finishPreload(err)
	if err != nil {
		return
	}
	ticker := time.NewTicker(localRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refreshCtx, cancel := context.WithTimeout(ctx, localRequestLimit)
			err := p.warm(refreshCtx)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				p.mu.Lock()
				p.state, p.err = "failed", fmt.Errorf("%s 保持更新失敗: %w", p.backend.label(), err)
				p.mu.Unlock()
				return
			}
		}
	}
}

// StopBackground prevents a refresh from racing the final summary.
func (p *LocalProvider) StopBackground() { p.stopBackground() }

// CancelPreloadIfLoading lets Stop finish promptly when startup is in flight.
// A canceled preload cannot be restarted by Final.
func (p *LocalProvider) CancelPreloadIfLoading() {
	p.mu.Lock()
	if p.state == "loading" {
		p.state, p.err = "failed", fmt.Errorf("%s 準備中に録音が終了したため要約を実施しません", p.backend.label())
		p.readyOnce.Do(func() { close(p.readyDone) })
		p.stopPreload()
	}
	p.mu.Unlock()
}

// Close stops background refresh and closes idle connections. The application
// calls it after Stop and the synchronous Final, so no summary request remains.
// It does not unload the model, which another client may be using.
func (p *LocalProvider) Close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.stopBackground()
	<-p.backgroundDone
	p.backend.closeIdle()
}

func (p *LocalProvider) Summarize(ctx context.Context, in Input) (Output, error) {
	p.mu.Lock()
	closed, state, err := p.closed, p.state, p.err
	p.mu.Unlock()
	label := p.backend.label()
	if closed {
		return Output{}, fmt.Errorf("%s provider は終了しています", label)
	}
	if state != "ready" {
		if err != nil {
			return Output{}, err
		}
		return Output{}, fmt.Errorf("%s モデルを準備中です", label)
	}
	limit := localRequestLimit
	if in.Final {
		limit = p.finalLimit
	}
	requestCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	p.requestMu.Lock()
	text, err := p.backend.summarize(requestCtx, BuildPrompt(in), replySchema(in))
	p.requestMu.Unlock()
	if err != nil {
		return Output{}, err
	}
	out, err := parseReply(in, []byte(text))
	if err != nil {
		return Output{}, err
	}
	// 今の話題だけ更新する方式では topic が空でもよい (前の値を保つ)。
	if (!in.TopicUpdate && strings.TrimSpace(out.Topic) == "") || strings.TrimSpace(out.Summary) == "" {
		return Output{}, fmt.Errorf("%s 要約の topic または summary が空です", label)
	}
	return out, nil
}

// boardSchema は会議ボードの JSON の形 (title / topic / summary)。
// 対応するサーバーには構造化出力として渡し、形の崩れた応答を防ぐ。
func boardSchema() map[string]any {
	return map[string]any{
		"type": "object", "properties": map[string]any{
			"title": map[string]string{"type": "string"},
			"topic": map[string]string{"type": "string"}, "summary": map[string]string{"type": "string"},
		}, "required": []string{"title", "topic", "summary"}, "additionalProperties": false,
	}
}
