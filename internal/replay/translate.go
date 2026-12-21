package replay

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/konono/sokki/internal/transcript"
	"github.com/konono/sokki/internal/translation"
)

// TranslateOptions は翻訳の再生条件。
type TranslateOptions struct {
	Provider string // ollama / omlx のみ (会議本文を外部 API へ送らない)
	Model    string
	URL      string
	Strategy string // pair / line
	// PromptFormat は chat (既定) / plamo (起動済みのサーバーで PLaMo Translate を使うとき)。
	PromptFormat string
	Launch       translation.LaunchFunc

	// Speed は保存時刻の間隔を何倍速で再生するか。0 以下なら Interval を使う。
	Speed float64
	// Interval は Speed を使わないときの固定の到着間隔。
	Interval time.Duration
	// StorePath は翻訳ログ (末尾 .translation.jsonl) の保存先。原本の場所は不可。
	// 同じ場所に訳文の一覧 (.ja.txt) もできる。
	StorePath string
	// ReadyTimeout はモデル準備を待つ上限。
	ReadyTimeout time.Duration
}

// VersionResult は 1 つの翻訳単位の 1 版。pair 方式では 2 行目で版が上がる。
type VersionResult struct {
	Unit     int       `json:"unit"`
	Version  int       `json:"version"`
	Lines    []int     `json:"lines"`
	Source   []string  `json:"source"`
	Accepted time.Time `json:"accepted"` // この版を作った確定行を渡した時刻
	FirstAt  time.Time `json:"first_text_at,omitempty"`
	DoneAt   time.Time `json:"done_at,omitempty"`
	State    string    `json:"state"`
	Japanese string    `json:"japanese,omitempty"`
	Error    string    `json:"error,omitempty"`
	// Superseded は、完了前に次の版 (2 行目による改訳) に置き換わったか。
	Superseded bool `json:"superseded,omitempty"`
}

// FirstMS は確定行を渡してから最初の日本語が出るまで (ミリ秒、出なければ -1)。
func (v VersionResult) FirstMS() float64 { return since(v.Accepted, v.FirstAt) }

// DoneMS は確定行を渡してから訳し終わるまで (ミリ秒、終わらなければ -1)。
func (v VersionResult) DoneMS() float64 { return since(v.Accepted, v.DoneAt) }

func since(a, b time.Time) float64 {
	if a.IsZero() || b.IsZero() {
		return -1
	}
	return float64(b.Sub(a).Microseconds()) / 1000
}

// TranslateRun は 1 回の再生結果。
type TranslateRun struct {
	Provider, Model, URL, Strategy string
	Lines                          int
	ReadyMS                        float64
	Versions                       []VersionResult
	Status                         string
}

// CheckLocalProvider は再生に使える provider か (ローカルだけ) を確かめる。
func CheckLocalProvider(p string) error {
	switch p {
	case "ollama", "omlx":
		return nil
	case "claude":
		return fmt.Errorf("claude は使えません: 再生は会議の本文を外部 API へ送らないため、ローカルの ollama / omlx だけを使います")
	default:
		return fmt.Errorf("翻訳 provider %q は再生に使えません (ollama / omlx)", p)
	}
}

// ReplayTranslation は確定行を保存時と同じ間隔 (Speed 倍) で翻訳ワーカーへ渡し、
// 版ごとに最初の日本語と完了の時刻を記録する。録音時と同じ Worker を使う。
func ReplayTranslation(ctx context.Context, lines []Line, o TranslateOptions) (TranslateRun, error) {
	if err := CheckLocalProvider(o.Provider); err != nil {
		return TranslateRun{}, err
	}
	root, ok := strings.CutSuffix(o.StorePath, ".translation.jsonl")
	if !ok || root == "" {
		return TranslateRun{}, fmt.Errorf("翻訳ログの保存先は .translation.jsonl で終わるパスにしてください: %q", o.StorePath)
	}
	if o.ReadyTimeout <= 0 {
		o.ReadyTimeout = 3 * time.Minute
	}
	run := TranslateRun{Provider: o.Provider, Model: o.Model, URL: o.URL, Strategy: o.Strategy, Lines: len(lines)}

	var mu sync.Mutex
	type key struct{ unit, version int }
	byKey := map[key]*VersionResult{}
	var order []key
	accepted := map[int]time.Time{} // 確定行 → 渡した時刻
	// Worker が版ごとに出す出来事を、起きた時刻つきで順にすべて受け取る。
	// (onUpdate は sink が処理する時点の最新状態なので、版 1 を飛ばしたり
	// 最初の文字と完了を同じ時刻にしたりする)
	onEvent := func(u translation.Unit, now time.Time) {
		mu.Lock()
		defer mu.Unlock()
		k := key{u.ID, u.Version}
		v := byKey[k]
		if v == nil {
			v = &VersionResult{Unit: u.ID, Version: u.Version, Lines: append([]int(nil), u.SourceIndices...)}
			for _, s := range u.Source {
				v.Source = append(v.Source, speech(s))
			}
			if n := len(u.SourceIndices); n > 0 {
				v.Accepted = accepted[u.SourceIndices[n-1]]
			}
			byKey[k] = v
			order = append(order, k)
			if prev := byKey[key{u.ID, u.Version - 1}]; prev != nil && prev.DoneAt.IsZero() {
				prev.Superseded = true
			}
		}
		v.State, v.Error = u.State, u.Error
		if strings.TrimSpace(u.Japanese) != "" {
			v.Japanese = u.Japanese
			if v.FirstAt.IsZero() {
				v.FirstAt = now
			}
		}
		if (u.State == "complete" || u.State == "final") && v.DoneAt.IsZero() {
			v.DoneAt = now
		}
	}
	w, err := translation.NewWithOptions(translation.Options{
		Provider: o.Provider, Model: o.Model, URL: o.URL, Strategy: o.Strategy, PromptFormat: o.PromptFormat, Launch: o.Launch,
		OnEvent: onEvent,
	}, root+".txt", nil, func(error) {}) // Worker は .txt を外して .translation.jsonl / .ja.txt を作る
	if err != nil {
		return TranslateRun{}, err
	}
	defer w.Close()

	start := time.Now()
	select {
	case <-w.ReadyDone():
	case <-time.After(o.ReadyTimeout):
		return TranslateRun{}, fmt.Errorf("モデルの準備が %v 以内に終わりませんでした", o.ReadyTimeout)
	case <-ctx.Done():
		return TranslateRun{}, ctx.Err()
	}
	if st := w.Status(); st.Readiness != "ready" {
		return TranslateRun{}, fmt.Errorf("翻訳モデルを準備できません: %s", st.ReadinessError)
	}
	run.ReadyMS = float64(time.Since(start).Microseconds()) / 1000

	t0 := time.Now()
	for i, l := range lines {
		if i > 0 {
			wait := gap(lines[0].Offset, l.Offset, i, o)
			if d := time.Until(t0.Add(wait)); d > 0 {
				select {
				case <-time.After(d):
				case <-ctx.Done():
					return TranslateRun{}, ctx.Err()
				}
			}
		}
		mu.Lock()
		accepted[i] = time.Now()
		mu.Unlock()
		w.Accept(i, fmt.Sprintf("[%s] %s", transcript.FormatOffset(l.Offset), l.Text))
	}
	st := w.Wait(w.CloseSource())
	run.Status = st.String()
	if st.StorageError != "" || len(st.Unsaved) > 0 {
		return run, fmt.Errorf("翻訳ログを保存できませんでした (未保存 %v): %s", st.Unsaved, st.StorageError)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, k := range order {
		run.Versions = append(run.Versions, *byKey[k])
	}
	return run, nil
}

// gap は i 行目を渡すまでの再生開始からの時間。
func gap(first, cur time.Duration, i int, o TranslateOptions) time.Duration {
	if o.Speed > 0 {
		return time.Duration(float64(cur-first) / o.Speed)
	}
	return time.Duration(i) * o.Interval
}

// speech は保存形式の [HH:MM:SS] を除いた本文。
func speech(s string) string {
	if strings.HasPrefix(s, "[") {
		if i := strings.Index(s, "]"); i >= 0 {
			return strings.TrimSpace(s[i+1:])
		}
	}
	return s
}

// Stats は再生結果の集計。
type Stats struct {
	Versions      int     `json:"versions"`
	Done          int     `json:"done"`
	Superseded    int     `json:"superseded"`
	Failed        int     `json:"failed"`
	Untranslated  int     `json:"untranslated"`
	FirstP50MS    float64 `json:"first_p50_ms"`
	FirstP95MS    float64 `json:"first_p95_ms"`
	FirstMaxMS    float64 `json:"first_max_ms"`
	DoneP50MS     float64 `json:"done_p50_ms"`
	DoneP95MS     float64 `json:"done_p95_ms"`
	DoneMaxMS     float64 `json:"done_max_ms"`
	DoneShortP95  float64 `json:"done_p95_ms_30words_or_less"`
	ShortVersions int     `json:"versions_30words_or_less"`
}

// Summarize は版ごとの結果を集計する。置き換わった版と未訳は時間の集計に入れず、件数で数える。
func (r TranslateRun) Summarize() Stats {
	var s Stats
	var first, done, short []float64
	for _, v := range r.Versions {
		s.Versions++
		switch {
		case v.Superseded:
			s.Superseded++
			continue
		case v.State == "failed":
			s.Failed++
			continue
		case v.State == "untranslated":
			s.Untranslated++
			continue
		}
		if ms := v.FirstMS(); ms >= 0 {
			first = append(first, ms)
		}
		if ms := v.DoneMS(); ms >= 0 {
			s.Done++
			done = append(done, ms)
			if words(v.Source) <= 30 {
				short = append(short, ms)
			}
		}
	}
	s.FirstP50MS, s.FirstP95MS, s.FirstMaxMS = pct(first, 50), pct(first, 95), pct(first, 100)
	s.DoneP50MS, s.DoneP95MS, s.DoneMaxMS = pct(done, 50), pct(done, 95), pct(done, 100)
	s.DoneShortP95, s.ShortVersions = pct(short, 95), len(short)
	return s
}

func words(src []string) int {
	n := 0
	for _, s := range src {
		n += len(strings.Fields(s))
	}
	return n
}

// pct は最近傍順位法のパーセンタイル (値が無ければ -1)。
func pct(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return -1
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(s) {
		i = len(s) - 1
	}
	return s[i]
}
