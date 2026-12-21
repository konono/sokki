package translation

import (
	"context"
	"fmt"
)

// Provider is private to the translation worker; both adapters have the same
// bounded request lifecycle, while only Ollama performs an actual warm load.
type Provider interface {
	preload(context.Context) error
	translate(context.Context, []string, []string, func(string)) (string, error)
	close()
}

func makeProvider(name, model, url, format string) (Provider, error) {
	if format != "" && format != FormatChat && name != "omlx" {
		return nil, fmt.Errorf("翻訳のプロンプト形式 %q は omlx だけで使えます", format)
	}
	switch name {
	case "ollama":
		return newClient(model, url)
	case "claude":
		return newClaude(model)
	case "omlx":
		return newOpenAIClientFormat(model, url, format)
	default:
		return nil, fmt.Errorf("翻訳 provider %q は未対応です", name)
	}
}
