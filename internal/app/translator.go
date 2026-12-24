package app

import (
	"context"
	"fmt"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/omlx"
	"github.com/konono/sokki/internal/translation"
)

// newTranslator は翻訳用に解決した設定 (translation.* が無ければ共通の llm.*) で
// 翻訳ワーカーを作る。表示用のラベルも返す。
//
// translation.provider: omlx で base_url を指定していなければ、sokki setup --omlx で
// 用意した oMLX を sokki が起動する (起動は翻訳ワーカーの背景準備の中で行い、録音を待たせない)。
// 翻訳ワーカーの Close でサーバーも止まる。
//
// onInterim を渡し、translation.interim が使える設定なら暫定訳も有効にする
// (分割画面かどうかは呼び出し側で確かめて、使えなければ nil を渡す)。
func newTranslator(cfg config.Config, path string, onUpdate func(translation.Unit), onStorageError func(error), onInterim func(translation.InterimResult)) (*translation.Worker, string, error) {
	provider, model, url := cfg.TranslationLLM()
	o := translation.Options{Provider: provider, Model: model, URL: url, Strategy: cfg.TranslateStrategy, PromptFormat: cfg.TranslatePromptFormat}
	if cfg.TranslateInterim && cfg.InterimTranslationProblem() == "" {
		o.OnInterim = onInterim
	}
	if provider == config.ProviderOMLX && url == "" && cfg.TranslateModelDir != "" {
		// 自分で取得したモデル (PLaMo など) を sokki が起動する oMLX に載せる。
		m := omlx.Model{Dir: cfg.TranslateModelDir, TrustRemoteCode: cfg.TranslateTrustRemoteCode}
		env, err := omlx.DefaultEnv()
		if err == nil {
			err = env.CheckModel(m, cfg.TranslatePromptFormat == config.TranslatePromptPLaMo)
		}
		if err != nil {
			return nil, translatorLabel(provider, model, cfg.TranslateStrategy),
				fmt.Errorf("%w\n対処: sokki setup --omlx (PLaMo は --plamo も) を実行し、translation.model_dir を確かめてください", err)
		}
		o.Model = m.ID()
		o.Launch = func(ctx context.Context) (string, func(), error) {
			s, err := env.StartModel(ctx, m)
			if err != nil {
				return "", nil, err
			}
			return s.BaseURL, s.Close, nil
		}
	} else if provider == config.ProviderOMLX && url == "" {
		env, err := omlx.DefaultEnv()
		if err == nil {
			err = env.Check()
		}
		if err != nil {
			return nil, translatorLabel(provider, model, cfg.TranslateStrategy),
				fmt.Errorf("%w\n対処: sokki setup --omlx を実行するか、起動済みの oMLX を translation.base_url で指定してください", err)
		}
		if o.Model == "" {
			o.Model = omlx.ModelID
		}
		o.Launch = func(ctx context.Context) (string, func(), error) {
			s, err := env.Start(ctx)
			if err != nil {
				return "", nil, err
			}
			return s.BaseURL, s.Close, nil
		}
	}
	label := translatorLabel(provider, o.Model, cfg.TranslateStrategy)
	if o.PromptFormat == config.TranslatePromptPLaMo {
		label += " (PLaMo 形式)"
	}
	if o.Launch != nil {
		label += " (sokki が oMLX を起動)"
	}
	w, err := translation.NewWithOptions(o, path, onUpdate, onStorageError)
	return w, label, err
}

func translatorLabel(provider, model, strategy string) string {
	if model == "" {
		model = "既定"
	}
	return fmt.Sprintf("%s / %s / %s", provider, model, strategy)
}
