// Package replay は保存済みの会議 (文字起こし・会議ボード・履歴) を読み取り専用で扱い、
// 棚卸しと、翻訳などの再生試験に使う。開発用で、配布するコマンドからは使わない。
//
// 原本は読むだけで、名前の変更も上書きもしない。会議の本文は外部へ送らない
// (再生に使える AI はローカルのものに限る)。
package replay

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Line は確定した 1 行。Index は 0 始まり (録音時に翻訳・要約へ渡す番号と同じ)。
type Line struct {
	Index  int
	Offset time.Duration // 会議開始からの時刻
	Text   string
}

// Transcript は文字起こしファイル (.txt) の中身。
type Transcript struct {
	Start     time.Time // ヘッダの開始時刻 (読めなければゼロ)
	Lines     []Line
	Completed bool // 終了行 (# 終了: ...) があるか
}

var (
	headerRe = regexp.MustCompile(`^# 会議文字起こし\s+開始: (\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})`)
	lineRe   = regexp.MustCompile(`^\[(\d{2}):(\d{2}):(\d{2})\]\s?(.*)$`)
)

// ReadTranscript は sokki が保存した文字起こしを読む。発言行は [HH:MM:SS] 本文。
func ReadTranscript(path string) (Transcript, error) {
	f, err := os.Open(path)
	if err != nil {
		return Transcript{}, err
	}
	defer f.Close()
	var t Transcript
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		s := sc.Text()
		if m := headerRe.FindStringSubmatch(s); m != nil {
			if at, err := time.ParseInLocation("2006-01-02 15:04:05", m[1], time.Local); err == nil {
				t.Start = at
			}
			continue
		}
		if strings.HasPrefix(s, "# 終了:") {
			t.Completed = true
			continue
		}
		m := lineRe.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		text := strings.TrimSpace(m[4])
		if text == "" {
			continue
		}
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		se, _ := strconv.Atoi(m[3])
		off := time.Duration(h)*time.Hour + time.Duration(mi)*time.Minute + time.Duration(se)*time.Second
		t.Lines = append(t.Lines, Line{Index: len(t.Lines), Offset: off, Text: text})
	}
	return t, sc.Err()
}

// Version は会議ボード履歴 (.history.md) の 1 版。
type Version struct {
	Version        int
	UpdatedAt      time.Time
	AppliedThrough int // 0 は記録なし
	Title          string
	Topic          string
	Summary        string
}

var (
	versionRe = regexp.MustCompile(`^<!-- 版 (\d+) / (\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}) -->$`)
	appliedRe = regexp.MustCompile(`^- 反映済みの発言: (\d+) 行目まで$`)
)

// ReadHistory は会議ボードの履歴を版ごとに読む。形式は board.Store が書くもの。
func ReadHistory(path string) ([]Version, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []Version
	var cur *Version
	section := ""
	var body []string
	flush := func() {
		if cur == nil {
			return
		}
		text := strings.TrimSpace(strings.Join(body, "\n"))
		switch section {
		case "topic":
			cur.Topic = text
		case "summary":
			cur.Summary = text
		}
		body = nil
	}
	// CRLF で保存・取得された場合も同じに読む。
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for i, s := range lines {
		// 版の区切り (---、空行、版の見出し) の "---" は本文に入れない。
		// 本文中の区切り線はそのまま残す。
		if s == "---" && nextVersionMarker(lines, i+1) {
			continue
		}
		if m := versionRe.FindStringSubmatch(s); m != nil {
			flush()
			if cur != nil {
				out = append(out, *cur)
			}
			n, _ := strconv.Atoi(m[1])
			at, _ := time.ParseInLocation("2006-01-02 15:04:05", m[2], time.Local)
			cur = &Version{Version: n, UpdatedAt: at}
			section = ""
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(s, "- タイトル: ") && section == "":
			cur.Title = strings.TrimSpace(strings.TrimPrefix(s, "- タイトル: "))
		case appliedRe.MatchString(s) && section == "":
			n, _ := strconv.Atoi(appliedRe.FindStringSubmatch(s)[1])
			cur.AppliedThrough = n
		case s == "## 今の話題":
			flush()
			section = "topic"
		case s == "## 要約":
			flush()
			section = "summary"
		default:
			if section != "" {
				body = append(body, s)
			}
		}
	}
	flush()
	if cur != nil {
		out = append(out, *cur)
	}
	return out, nil
}

// nextVersionMarker は i 以降の最初の空でない行が版の見出しかを返す。
func nextVersionMarker(lines []string, i int) bool {
	for ; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		return versionRe.MatchString(lines[i])
	}
	return false
}

// Files は 1 つの会議に属するファイル (存在するものだけ)。
type Files struct {
	Base        string // 例: 2026-01-02_150405 または 2026-01-02_150405_タイトル
	Transcript  string
	Board       string // .md
	History     string // .history.md
	State       string // .<base>.board.json
	Japanese    string // .ja.txt
	Translation string // .translation.jsonl
}

var baseRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}_\d{6}(?:-\d+)?)(_.+)?$`)

// Group は保存先ディレクトリのファイルを、同じベース名の会議ごとにまとめる。
// 更新日時では結ばない。会議と認めない名前のファイルは others に返す。
func Group(dir string) (meetings []Files, others []string, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	by := map[string]*Files{}
	get := func(base string) *Files {
		if f, ok := by[base]; ok {
			return f
		}
		f := &Files{Base: base}
		by[base] = f
		return f
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		path := filepath.Join(dir, name)
		var base, kind string
		switch {
		case strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".board.json"):
			base, kind = strings.TrimSuffix(strings.TrimPrefix(name, "."), ".board.json"), "state"
		case strings.HasSuffix(name, ".history.md"):
			base, kind = strings.TrimSuffix(name, ".history.md"), "history"
		case strings.HasSuffix(name, ".translation.jsonl"):
			base, kind = strings.TrimSuffix(name, ".translation.jsonl"), "translation"
		case strings.HasSuffix(name, ".ja.txt"):
			base, kind = strings.TrimSuffix(name, ".ja.txt"), "japanese"
		case strings.HasSuffix(name, ".md"):
			base, kind = strings.TrimSuffix(name, ".md"), "board"
		case strings.HasSuffix(name, ".txt"):
			base, kind = strings.TrimSuffix(name, ".txt"), "transcript"
		}
		if kind == "" || !baseRe.MatchString(base) {
			others = append(others, name)
			continue
		}
		f := get(base)
		switch kind {
		case "state":
			f.State = path
		case "history":
			f.History = path
		case "translation":
			f.Translation = path
		case "japanese":
			f.Japanese = path
		case "board":
			f.Board = path
		case "transcript":
			f.Transcript = path
		}
	}
	for _, f := range by {
		meetings = append(meetings, *f)
	}
	sort.Slice(meetings, func(i, j int) bool { return meetings[i].Base < meetings[j].Base })
	sort.Strings(others)
	return meetings, others, nil
}

// ID は会議の匿名 ID (開始日時だけ。タイトルは含めない)。
func (f Files) ID() string {
	if m := baseRe.FindStringSubmatch(f.Base); m != nil {
		return m[1]
	}
	return f.Base
}

// Find は ID (開始日時) かベース名で会議を探す。
func Find(meetings []Files, key string) (Files, error) {
	var hit []Files
	for _, m := range meetings {
		if m.ID() == key || m.Base == key {
			hit = append(hit, m)
		}
	}
	switch len(hit) {
	case 1:
		return hit[0], nil
	case 0:
		return Files{}, fmt.Errorf("会議 %q が見つかりません (inventory の id を指定)", key)
	default:
		return Files{}, fmt.Errorf("会議 %q に一致するものが %d 件あります (ベース名で指定)", key, len(hit))
	}
}
