package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/konono/sokki/internal/replay"
)

// translateKey は翻訳の比較用ファイルの正解。比較用ファイルとは別に置き、採点が終わるまで開かない。
type translateKey struct {
	Blind    string            `json:"blind_id"`
	Meeting  string            `json:"meeting"`
	Model    string            `json:"model"`
	Strategy string            `json:"strategy"`
	Run      int               `json:"run"`
	Blocks   int               `json:"blocks"`
	Skipped  replay.BlockSkips `json:"skipped"`
	// AIsLocal は区間ごと (1 始まりの区間番号の順) に、A がローカルの AI か。
	AIsLocal []bool `json:"a_is_local"`
}

func runTranslateBlind(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("translate-blind", flag.ContinueOnError)
	src := fs.String("src", "", "保存済みの会議のディレクトリ (読み取りのみ)")
	out := fs.String("out", "", "結果の出力先 (-src の外)")
	meeting := fs.String("meeting", "", "会議の id (inventory の id、開始日時)")
	runPath := fs.String("run", "", "sokki-replay translate の詳細 (translate-...-runN.json)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *runPath == "" {
		return errors.New("-run を指定してください")
	}
	s, o, err := outsideSource(*src, *out)
	if err != nil {
		return err
	}
	meetings, _, err := replay.Group(s)
	if err != nil {
		return err
	}
	m, err := replay.Find(meetings, *meeting)
	if err != nil {
		return err
	}
	if m.Translation == "" {
		return fmt.Errorf("会議 %s に対照の翻訳ログ (.translation.jsonl) がありません", m.ID())
	}
	ref, err := replay.ReadTranslationLog(m.Translation)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(*runPath)
	if err != nil {
		return err
	}
	var run struct {
		Meeting  string                 `json:"meeting"`
		Run      int                    `json:"run"`
		Model    string                 `json:"model"`
		Strategy string                 `json:"strategy"`
		Versions []replay.VersionResult `json:"versions"`
	}
	if err := json.Unmarshal(raw, &run); err != nil {
		return fmt.Errorf("%s: %w", *runPath, err)
	}
	if run.Meeting != m.ID() {
		return fmt.Errorf("-run は別の会議の結果です (%s)", filepath.Base(*runPath))
	}

	blocks, skip := replay.TranslationBlocks(ref, run.Versions)
	id := replay.BlindID(m.ID())
	key := translateKey{Blind: id, Meeting: m.ID(), Model: run.Model, Strategy: run.Strategy, Run: run.Run,
		Blocks: len(blocks), Skipped: skip}
	pairPath := filepath.Join(o, "translate-pair-"+id+".md")
	if len(blocks) > 0 {
		var md string
		md, key.AIsLocal = replay.BlindTranslationPair(m.ID(), blocks)
		if err := os.WriteFile(pairPath, []byte(md), 0o600); err != nil {
			return err
		}
	} else if err := os.Remove(pairPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		// 前回の比較用ファイルを残すと、比べられない会議が採点されてしまう。
		return fmt.Errorf("remove stale %s: %w", pairPath, err)
	}
	if err := writeJSON(filepath.Join(o, "translate-key-"+id+".json"), key); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s: blocks=%d skipped=%d (ref unfinished=%d, local missing=%d, range mismatch=%d, source differs=%d)\n",
		id, len(blocks), skip.Total(), skip.RefUnfinished, skip.LocalMissing, skip.RangeMismatch, skip.SourceDiffers)
	if len(blocks) == 0 {
		fmt.Fprintln(stdout, "  比べられる区間がありません (比較用ファイルは作りません)")
	}
	return nil
}
