package replay

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
	"unicode"
)

// 会議ごとに付ける問題の種類。
const (
	IssueNoTranscript   = "transcript_missing"    // 会議ボード等はあるが文字起こしが無い
	IssueEmpty          = "transcript_empty"      // 発言行が無い
	IssueIncomplete     = "incomplete"            // 終了行が無い (録音が途中で止まった等)
	IssueNoBoard        = "board_missing"         // 履歴・控えはあるが会議ボード (.md) が無い
	IssueNoHistory      = "history_missing"       // 会議ボードはあるが履歴が無い
	IssueNoState        = "state_missing"         // 会議ボードはあるが控え (.board.json) が無い
	IssueInvalidState   = "state_invalid"         // 控え (.board.json) を読めない・JSON として壊れている
	IssueVersionGap     = "history_version_gap"   // 履歴の版が 1 から連番になっていない
	IssueStateMismatch  = "state_version_differs" // 控えの版と履歴の最新版が違う
	IssueBoardEdited    = "board_maybe_edited"    // 会議ボードが履歴の最新版と一致しない (手動修正の可能性)
	IssueAppliedBeyond  = "applied_beyond_lines"  // 反映行が文字起こしの行数を超える
	IssueNoAppliedLines = "history_without_lines" // 履歴に反映行の記録が無い版がある
)

// Meeting は 1 会議の棚卸し結果。
type Meeting struct {
	ID       string `json:"id"`   // 開始日時 (匿名 ID)
	Base     string `json:"base"` // ファイルのベース名 (タイトルを含むことがある。外へ出さない)
	Renamed  bool   `json:"renamed"`
	Language string `json:"language"` // en / ja / mixed / unknown (本文の文字種による推定)

	Lines        int     `json:"lines"`
	DurationSec  int     `json:"duration_sec"`
	Completed    bool    `json:"completed"`
	NumericShare float64 `json:"numeric_share"` // 数字を含む行の割合

	Board           bool  `json:"board"`
	HistoryVersions int   `json:"history_versions"`
	AppliedByVer    []int `json:"applied_by_version,omitempty"` // 版ごとの反映行 (0 は記録なし)
	StateVersion    int   `json:"state_version"`
	StateApplied    int   `json:"state_applied"`
	Translation     bool  `json:"translation"`

	// Provider は会議ボードを作った AI。ファイルに記録が無いので常に unknown (推定で埋めない)。
	Provider string   `json:"provider"`
	Issues   []string `json:"issues,omitempty"`
	Split    string   `json:"split"` // tune / final
}

// Report は棚卸し全体。
type Report struct {
	Source   string         `json:"source"`
	Created  time.Time      `json:"created"`
	Counts   map[string]int `json:"file_counts"`
	Others   []string       `json:"other_files"`
	Meetings []Meeting      `json:"meetings"`
}

// Inventory は保存先ディレクトリを読み取り専用で調べる。
func Inventory(dir string, now time.Time) (Report, error) {
	groups, others, err := Group(dir)
	if err != nil {
		return Report{}, err
	}
	r := Report{Source: dir, Created: now, Counts: map[string]int{}, Others: others}
	for _, g := range groups {
		m := Meeting{ID: g.ID(), Base: g.Base, Renamed: g.Base != g.ID(), Provider: "unknown", Language: "unknown"}
		count := func(path, kind string) bool {
			if path != "" {
				r.Counts[kind]++
				return true
			}
			return false
		}
		hasT := count(g.Transcript, "transcript")
		m.Board = count(g.Board, "board")
		hasH := count(g.History, "history")
		hasS := count(g.State, "board_state")
		m.Translation = count(g.Translation, "translation")
		count(g.Japanese, "japanese")

		if hasT {
			t, err := ReadTranscript(g.Transcript)
			if err != nil {
				return Report{}, fmt.Errorf("%s: %w", g.Transcript, err)
			}
			m.Lines, m.Completed = len(t.Lines), t.Completed
			if n := len(t.Lines); n > 0 {
				m.DurationSec = int(t.Lines[n-1].Offset.Seconds())
			}
			m.Language, m.NumericShare = classify(t.Lines)
			if m.Lines == 0 {
				m.add(IssueEmpty)
			}
			if !m.Completed {
				m.add(IssueIncomplete)
			}
		} else {
			m.add(IssueNoTranscript)
		}
		if (hasH || hasS) && !m.Board {
			m.add(IssueNoBoard)
		}
		if m.Board && !hasH {
			m.add(IssueNoHistory)
		}
		if m.Board && !hasS {
			m.add(IssueNoState)
		}
		var versions []Version
		if hasH {
			if versions, err = ReadHistory(g.History); err != nil {
				return Report{}, fmt.Errorf("%s: %w", g.History, err)
			}
			m.HistoryVersions = len(versions)
			missing := false
			for i, v := range versions {
				m.AppliedByVer = append(m.AppliedByVer, v.AppliedThrough)
				if v.Version != i+1 {
					m.add(IssueVersionGap)
				}
				if v.AppliedThrough == 0 && strings.TrimSpace(v.Summary) != "" {
					missing = true
				}
				if hasT && v.AppliedThrough > m.Lines {
					m.add(IssueAppliedBeyond)
				}
			}
			if missing {
				m.add(IssueNoAppliedLines)
			}
		}
		if hasS {
			if v, applied, err := readState(g.State); err != nil {
				m.add(IssueInvalidState) // 版・反映行は不明 (0 のまま) なので比較もしない
			} else {
				m.StateVersion, m.StateApplied = v, applied
				if hasH && len(versions) > 0 && versions[len(versions)-1].Version != v {
					m.add(IssueStateMismatch)
				}
				if hasT && applied > m.Lines {
					m.add(IssueAppliedBeyond)
				}
			}
		}
		if m.Board && hasH {
			edited, err := boardDiffersFromHistory(g.Board, g.History)
			if err != nil {
				return Report{}, err
			}
			if edited {
				m.add(IssueBoardEdited)
			}
		}
		r.Meetings = append(r.Meetings, m)
	}
	assignSplit(r.Meetings)
	return r, nil
}

func (m *Meeting) add(issue string) {
	for _, s := range m.Issues {
		if s == issue {
			return
		}
	}
	m.Issues = append(m.Issues, issue)
}

// classify は本文の文字種から言語を推定し、数字を含む行の割合を返す。
func classify(lines []Line) (string, float64) {
	var latin, cjk, numeric int
	for _, l := range lines {
		hasDigit := false
		for _, r := range l.Text {
			switch {
			case r < unicode.MaxASCII && unicode.IsLetter(r):
				latin++
			case unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han):
				cjk++
			}
			if unicode.IsDigit(r) {
				hasDigit = true
			}
		}
		if hasDigit {
			numeric++
		}
	}
	share := 0.0
	if len(lines) > 0 {
		share = float64(numeric) / float64(len(lines))
	}
	total := latin + cjk
	switch {
	case total == 0:
		return "unknown", share
	case float64(latin)/float64(total) >= 0.8:
		return "en", share
	case float64(cjk)/float64(total) >= 0.5:
		return "ja", share
	default:
		return "mixed", share
	}
}

func readState(path string) (version, applied int, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, err
	}
	var s struct {
		Version        int `json:"version"`
		AppliedThrough int `json:"applied_through"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return 0, 0, err
	}
	return s.Version, s.AppliedThrough, nil
}

// boardDiffersFromHistory は会議ボード (.md) が履歴の最新版の本文と一致しないかを返す。
// sokki は公開のたびに同じ Markdown を両方へ書くので、違いは手で直した可能性を示す。
func boardDiffersFromHistory(boardPath, historyPath string) (bool, error) {
	md, err := os.ReadFile(boardPath)
	if err != nil {
		return false, err
	}
	hist, err := os.ReadFile(historyPath)
	if err != nil {
		return false, err
	}
	// Windows で CRLF になっていても同じに比べる。
	md = bytes.ReplaceAll(md, []byte("\r\n"), []byte("\n"))
	hist = bytes.ReplaceAll(hist, []byte("\r\n"), []byte("\n"))
	i := bytes.LastIndex(hist, []byte("\n<!-- 版 "))
	if i < 0 {
		return true, nil
	}
	rest := hist[i+1:]
	j := bytes.Index(rest, []byte("-->\n\n"))
	if j < 0 {
		return true, nil
	}
	return !bytes.Equal(bytes.TrimSpace(rest[j+len("-->\n\n"):]), bytes.TrimSpace(md)), nil
}

// assignSplit は会議を調整用 (tune) と最終評価用 (final) に分ける。
// ID (開始日時) のハッシュだけで決めるので、会議が増えても既存の割当ては変わらず、
// 同じ ID (同じ会議の別版) は言語や長さが違っても必ず同じ側になる。
func assignSplit(ms []Meeting) {
	for i := range ms {
		ms[i].Split = splitOf(ms[i].ID)
	}
}

// splitOf はハッシュの先頭ビットでおよそ半々に分ける (他の会議に依存しない)。
func splitOf(id string) string {
	sum := sha256.Sum256([]byte("sokki-replay-split-v2:" + id))
	if sum[0]&1 == 0 {
		return "final"
	}
	return "tune"
}

func sizeBucket(sec int) string {
	switch {
	case sec < 15*60:
		return "short"
	case sec < 60*60:
		return "medium"
	default:
		return "long"
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// WriteSummary は件数だけの要約を書く (タイトル・本文・ファイル名を含めない)。
// 会話やレビューに貼っても会議の中身が出ない形にする。
func (r Report) WriteSummary(w io.Writer) {
	fmt.Fprintf(w, "meetings: %d (other files: %d)\n", len(r.Meetings), len(r.Others))
	for _, k := range []string{"transcript", "board", "history", "board_state", "translation", "japanese"} {
		fmt.Fprintf(w, "  %-12s %d\n", k, r.Counts[k])
	}
	tally := func(label string, f func(Meeting) string) {
		c := map[string]int{}
		for _, m := range r.Meetings {
			c[f(m)]++
		}
		keys := make([]string, 0, len(c))
		for k := range c {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(w, "%s:", label)
		for _, k := range keys {
			fmt.Fprintf(w, " %s=%d", k, c[k])
		}
		fmt.Fprintln(w)
	}
	tally("language", func(m Meeting) string { return m.Language })
	tally("length", func(m Meeting) string { return sizeBucket(m.DurationSec) })
	tally("split", func(m Meeting) string { return m.Split })
	tally("provider", func(m Meeting) string { return m.Provider })
	issues := map[string]int{}
	clean := 0
	for _, m := range r.Meetings {
		if len(m.Issues) == 0 {
			clean++
		}
		for _, s := range m.Issues {
			issues[s]++
		}
	}
	keys := make([]string, 0, len(issues))
	for k := range issues {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Fprintf(w, "no issues: %d\n", clean)
	for _, k := range keys {
		fmt.Fprintf(w, "  %-24s %d\n", k, issues[k])
	}
	usable := 0
	for _, m := range r.Meetings {
		if m.boardReplayable() {
			usable++
		}
	}
	fmt.Fprintf(w, "board replay candidates (complete, history with lines, not edited): %d\n", usable)
}

// boardReplayable は会議ボードの比較に、同じ区間で再生できる会議かを返す。
func (m Meeting) boardReplayable() bool {
	if !m.Completed || m.HistoryVersions == 0 || m.Lines == 0 {
		return false
	}
	for _, s := range m.Issues {
		switch s {
		case IssueBoardEdited, IssueNoAppliedLines, IssueAppliedBeyond, IssueVersionGap, IssueNoTranscript:
			return false
		}
	}
	return true
}
