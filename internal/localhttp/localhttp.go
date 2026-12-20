// Package localhttp は、同じ Mac 上で動くローカル LLM サーバー (Ollama・oMLX) への
// HTTP 接続に共通する決まりをまとめる。会議の内容を外へ出さないため、宛先は
// 数値の loopback IP に限り、プロキシとリダイレクトは使わない。
package localhttp

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ParseLoopback は http://<数値 loopback IP>:<port>[path] だけを受け付ける。
// allowPath が false ならパスも拒否する。label はエラーに出す名前 (例: "翻訳 URL")。
func ParseLoopback(raw string, allowPath bool, label string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.Port() == "" {
		return nil, fmt.Errorf("%s は http://127.0.0.1:PORT 形式で指定してください", label)
	}
	if !allowPath && u.Path != "" {
		return nil, fmt.Errorf("%s にパスは指定できません", label)
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("%s は数値 loopback IP のみ指定できます", label)
	}
	port, portErr := strconv.Atoi(u.Port())
	if portErr != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("%s のポートが不正です", label)
	}
	return u, nil
}

// Client はプロキシ環境変数を無視し、リダイレクトに従わない HTTP クライアント。
// timeout が 0 なら上限なし (呼び出し側の context で打ち切る)。
func Client(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
