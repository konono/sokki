package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/ipc"
)

// llm.provider: omlx に URL が無ければ、理由を残して要約だけを無効にする。
// sokki が管理する oMLX には翻訳用のモデルしか無いので、要約には使わない。
func TestStartSummarizerOMLXNeedsBaseURL(t *testing.T) {
	lv, _, _ := newTestLive(t)
	cfg := config.Default()
	cfg.AutoSummary = true
	cfg.SummaryProvider, cfg.SummaryModel = config.ProviderOMLX, "qwen"

	w, err := startSummarizer(cfg, lv)
	if err == nil || w != nil {
		t.Fatalf("w=%v err=%v", w, err)
	}
	resp := lv.Handle(ipc.Request{Op: ipc.OpStatus})
	if msg, _ := resp.Summary["last_error"].(string); !strings.Contains(msg, "llm.base_url") {
		t.Errorf("理由が残っていない: %+v", resp.Summary)
	}
}

func TestStartSummarizerOMLXRejectsSummaryCommand(t *testing.T) {
	lv, _, _ := newTestLive(t)
	cfg := config.Default()
	cfg.AutoSummary = true
	cfg.SummaryProvider, cfg.SummaryModel, cfg.SummaryBaseURL = config.ProviderOMLX, "qwen", "http://127.0.0.1:8000/v1"
	cfg.SummaryCommand = []string{"x"}
	if w, err := startSummarizer(cfg, lv); err == nil || w != nil || !strings.Contains(err.Error(), "summary.command") {
		t.Fatalf("w=%v err=%v", w, err)
	}
}

func TestStartSummarizerOMLXCreatesWorker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"O"},"finish_reason":"length"}]}`))
	}))
	defer srv.Close()
	lv, _, _ := newTestLive(t)
	cfg := config.Default()
	cfg.AutoSummary = true
	cfg.SummaryProvider, cfg.SummaryModel, cfg.SummaryBaseURL = config.ProviderOMLX, "qwen", srv.URL+"/v1"

	w, err := startSummarizer(cfg, lv)
	if err != nil || w == nil {
		t.Fatalf("w=%v err=%v", w, err)
	}
	defer w.CloseProvider()
	select {
	case <-w.ReadyDone():
	case <-time.After(5 * time.Second):
		t.Fatal("preload did not finish")
	}
	resp := lv.Handle(ipc.Request{Op: ipc.OpStatus})
	if resp.Summary["enabled"] != true || resp.Summary["readiness"] != "ready" {
		t.Errorf("status = %+v", resp.Summary)
	}
}
