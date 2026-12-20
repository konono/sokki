package summarizer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeOMLX は /v1/chat/completions だけを持つ偽の OpenAI 互換サーバー。
type fakeOMLX struct {
	mu       sync.Mutex
	bodies   []map[string]any
	reply    func(body map[string]any) (int, string)
	srv      *httptest.Server
	warmGate chan struct{} // nil でなければ warm 要求をここで止める
}

func newFakeOMLX(t *testing.T, reply func(map[string]any) (int, string)) *fakeOMLX {
	t.Helper()
	f := &fakeOMLX{reply: reply}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		gate := f.warmGate
		f.mu.Unlock()
		if gate != nil && body["max_tokens"] == float64(1) {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		code, text := f.reply(body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, text)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeOMLX) baseURL() string { return f.srv.URL + "/v1" }

func (f *fakeOMLX) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.bodies...)
}

func completion(content, finish string) string {
	b, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": content}, "finish_reason": finish}},
	})
	return string(b)
}

// boardReply は warm (max_tokens 1) には "length"、要約には与えた本文を返す。
func boardReply(content, finish string) func(map[string]any) (int, string) {
	return func(body map[string]any) (int, string) {
		if body["max_tokens"] == float64(1) {
			return 200, completion("O", "length")
		}
		return 200, completion(content, finish)
	}
}

func readyProvider(t *testing.T, p *LocalProvider) {
	t.Helper()
	select {
	case <-p.ReadyDone():
	case <-time.After(5 * time.Second):
		t.Fatal("preload did not finish")
	}
	if st, err := p.Readiness(); st != "ready" {
		t.Fatalf("readiness = %q, %v", st, err)
	}
}

func sampleInput() Input {
	return Input{NewLines: []Line{{Index: 1, At: "10:00:00", Text: "We will ship on Friday."}}, MaxChars: 2000}
}

func TestOMLXProviderSummarizes(t *testing.T) {
	f := newFakeOMLX(t, boardReply(`{"title":"出荷判断","topic":"出荷日","summary":"金曜に出荷する。"}`, "stop"))
	p, err := NewOMLXProvider("qwen4-35b-a3b-4bit", f.baseURL())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Name() != "omlx" {
		t.Fatalf("name = %q", p.Name())
	}
	readyProvider(t, p)
	out, err := p.Summarize(context.Background(), sampleInput())
	if err != nil {
		t.Fatal(err)
	}
	if out.Title != "出荷判断" || out.Topic != "出荷日" || out.Summary != "金曜に出荷する。" {
		t.Fatalf("out = %+v", out)
	}
	reqs := f.requests()
	last := reqs[len(reqs)-1]
	if last["model"] != "qwen4-35b-a3b-4bit" || last["stream"] != false || last["max_tokens"] != float64(localTokenCap) {
		t.Fatalf("request = %v", last)
	}
	if last["reasoning_effort"] != "none" {
		t.Fatalf("thinking must be disabled: %v", last["reasoning_effort"])
	}
	if kw, _ := last["chat_template_kwargs"].(map[string]any); kw["enable_thinking"] != false {
		t.Fatalf("chat_template_kwargs = %v", last["chat_template_kwargs"])
	}
	rf, _ := last["response_format"].(map[string]any)
	js, _ := rf["json_schema"].(map[string]any)
	schema, _ := js["schema"].(map[string]any)
	if rf["type"] != "json_schema" || schema["type"] != "object" {
		t.Fatalf("response_format = %v", last["response_format"])
	}
	msgs, _ := last["messages"].([]any)
	m0, _ := msgs[0].(map[string]any)
	if !strings.Contains(m0["content"].(string), "We will ship on Friday.") {
		t.Fatalf("prompt does not carry the new line: %v", m0["content"])
	}
	if _, ok := reqs[0]["response_format"]; ok || reqs[0]["max_tokens"] != float64(1) {
		t.Fatalf("warm request must be a 1-token plain request: %v", reqs[0])
	}
}

func TestOMLXProviderRejectsBadOutput(t *testing.T) {
	cases := map[string]func(map[string]any) (int, string){
		"length":      boardReply(`{"title":"t","topic":"a","summary":"b`, "length"),
		"broken JSON": boardReply(`not json`, "stop"),
		"empty topic": boardReply(`{"title":"t","topic":"","summary":"b"}`, "stop"),
		"no choices": func(body map[string]any) (int, string) {
			if body["max_tokens"] == float64(1) {
				return 200, completion("O", "length")
			}
			return 200, `{"choices":[]}`
		},
		"http 500": func(body map[string]any) (int, string) {
			if body["max_tokens"] == float64(1) {
				return 200, completion("O", "length")
			}
			return 500, `{"error":{"message":"boom"}}`
		},
		"error field": func(body map[string]any) (int, string) {
			if body["max_tokens"] == float64(1) {
				return 200, completion("O", "length")
			}
			return 200, `{"error":{"message":"model not found"}}`
		},
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeOMLX(t, reply)
			p, err := NewOMLXProvider("m", f.baseURL())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			readyProvider(t, p)
			if out, err := p.Summarize(context.Background(), sampleInput()); err == nil {
				t.Fatalf("want error, got %+v", out)
			}
		})
	}
}

func TestOMLXProviderPreloadFailure(t *testing.T) {
	f := newFakeOMLX(t, func(map[string]any) (int, string) { return 404, `{"error":"model not found"}` })
	p, err := NewOMLXProvider("missing", f.baseURL())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	<-p.ReadyDone()
	st, rerr := p.Readiness()
	if st != "failed" || rerr == nil || !strings.Contains(rerr.Error(), "oMLX 準備失敗") {
		t.Fatalf("readiness = %q, %v", st, rerr)
	}
	if _, err := p.Summarize(context.Background(), sampleInput()); err == nil {
		t.Fatal("summarize must fail after a failed preload")
	}
}

func TestOMLXProviderCancelWhileLoading(t *testing.T) {
	f := newFakeOMLX(t, boardReply(`{"title":"t","topic":"a","summary":"b"}`, "stop"))
	f.warmGate = make(chan struct{})
	p, err := NewOMLXProvider("m", f.baseURL())
	if err != nil {
		t.Fatal(err)
	}
	p.CancelPreloadIfLoading()
	<-p.ReadyDone()
	done := make(chan struct{})
	go func() { p.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close blocked on a canceled preload")
	}
	if st, _ := p.Readiness(); st != "failed" {
		t.Fatalf("readiness = %q", st)
	}
	if _, err := p.Summarize(context.Background(), sampleInput()); err == nil {
		t.Fatal("summarize must fail after Close")
	}
}

func TestOMLXProviderConfigErrors(t *testing.T) {
	for _, tc := range []struct{ model, url string }{
		{"", "http://127.0.0.1:8000/v1"},
		{"m", ""},
		{"m", "http://192.0.2.10:8000/v1"},
		{"m", "https://127.0.0.1:8000/v1"},
		{"m", "http://localhost:8000/v1"},
		{"m", "http://127.0.0.1/v1"},
	} {
		if p, err := NewOMLXProvider(tc.model, tc.url); err == nil {
			p.Close()
			t.Errorf("NewOMLXProvider(%q, %q) must fail", tc.model, tc.url)
		}
	}
}

func TestOllamaProviderStillSummarizes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		msgs, _ := body["messages"].([]any)
		reply := map[string]any{"model": "gemma", "done": true, "done_reason": "load", "message": map[string]string{"content": ""}}
		if len(msgs) > 0 {
			if body["format"] == nil {
				http.Error(w, "summary must send a format schema", 400)
				return
			}
			reply["done_reason"] = "stop"
			reply["message"] = map[string]string{"content": `{"title":"t","topic":"a","summary":"b"}`}
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))
	defer srv.Close()
	p, err := NewOllamaProvider("gemma", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Name() != "ollama" {
		t.Fatalf("name = %q", p.Name())
	}
	readyProvider(t, p)
	out, err := p.Summarize(context.Background(), sampleInput())
	if err != nil || out.Topic != "a" || out.Summary != "b" {
		t.Fatalf("out = %+v, err = %v", out, err)
	}
}
