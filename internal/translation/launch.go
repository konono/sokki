package translation

import (
	"context"
	"errors"
	"sync"
)

// LaunchFunc starts a local server that sokki owns and returns its
// OpenAI-compatible base URL and a function that stops it.
type LaunchFunc func(ctx context.Context) (baseURL string, stop func(), err error)

// launchProvider starts the server inside the background preload, so that a
// slow server start never delays recording or the saving of source lines.
// generate only calls translate after preload succeeded.
type launchProvider struct {
	launch LaunchFunc
	model  string
	format string // FormatChat (default) or FormatPLaMo

	mu     sync.Mutex
	inner  *openAIClient
	stop   func()
	closed bool
}

func (p *launchProvider) preload(ctx context.Context) error {
	url, stop, err := p.launch(ctx)
	if err != nil {
		return err
	}
	inner, err := newOpenAIClientFormat(p.model, url, p.format)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		stop()
		return errors.New("stopped_before_ready")
	}
	p.stop = stop
	p.inner = inner
	p.mu.Unlock()
	if err != nil {
		return err
	}
	return inner.preload(ctx)
}

func (p *launchProvider) translate(ctx context.Context, contextLines, target []string, partial func(string)) (string, error) {
	p.mu.Lock()
	inner := p.inner
	p.mu.Unlock()
	if inner == nil {
		return "", errors.New("oMLX が起動していません")
	}
	return inner.translate(ctx, contextLines, target, partial)
}

func (p *launchProvider) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.inner != nil {
		p.inner.close()
	}
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
}
