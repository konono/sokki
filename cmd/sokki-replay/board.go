package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/konono/sokki/internal/replay"
	"github.com/konono/sokki/internal/summarizer"
)

// boardKey は比較用ファイルの正解 (どちらがローカルの AI か)。採点が終わるまで見ない。
type boardKey struct {
	Blind    string `json:"blind_id"`
	Meeting  string `json:"meeting"`
	AIsLocal bool   `json:"a_is_local"`
	Mode     string `json:"mode"`
	Partial  bool   `json:"partial"`
	Model    string `json:"model"`
	// Comparable が false なら比較用ファイルは作らず、採点対象から外す (Reason に理由)。
	Comparable bool   `json:"comparable"`
	Reason     string `json:"reason,omitempty"`
}

func runBoard(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("board", flag.ContinueOnError)
	src := fs.String("src", "", "保存済みの会議のディレクトリ (読み取りのみ)")
	out := fs.String("out", "", "結果の出力先 (-src の外)")
	meeting := fs.String("meeting", "", "会議の id (inventory の id、開始日時)。-split と同時には使えない")
	split := fs.String("split", "", "tune / final: 会議ボードを再生できる会議のうち、この割当てのものを全部使う")
	max := fs.Int("max", 0, "-split で使う会議の上限 (0 は全部)")
	provider := fs.String("provider", "omlx", "要約 AI: omlx / ollama (claude は不可)")
	model := fs.String("model", "", "モデル (omlx で -base-url なしなら sokki setup --omlx のモデル)")
	baseURL := fs.String("base-url", "", "起動済みサーバーの URL (omlx で省略すると sokki の oMLX を起動)")
	readyTimeout := fs.Duration("ready-timeout", 5*time.Minute, "モデルの準備を待つ上限")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := replay.CheckLocalProvider(*provider); err != nil {
		return err
	}
	if (*meeting == "") == (*split == "") {
		return errors.New("-meeting か -split のどちらか一方を指定してください")
	}
	if *split != "" && *split != "tune" && *split != "final" {
		return fmt.Errorf("-split は tune / final です: %q", *split)
	}
	if *provider == "ollama" && *baseURL == "" {
		*baseURL = "http://127.0.0.1:11434"
	}
	s, o, err := outsideSource(*src, *out)
	if err != nil {
		return err
	}
	meetings, _, err := replay.Group(s)
	if err != nil {
		return err
	}
	var targets []replay.Files
	if *meeting != "" {
		m, err := replay.Find(meetings, *meeting)
		if err != nil {
			return err
		}
		targets = append(targets, m)
	} else {
		r, err := replay.Inventory(s, time.Now())
		if err != nil {
			return err
		}
		for _, m := range r.Meetings {
			if m.Split != *split || !m.BoardReplayable() {
				continue
			}
			f, err := replay.Find(meetings, m.Base)
			if err != nil {
				return err
			}
			targets = append(targets, f)
			if *max > 0 && len(targets) >= *max {
				break
			}
		}
	}
	if len(targets) == 0 {
		return errors.New("再生できる会議がありません")
	}
	if err := os.MkdirAll(o, 0o700); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	url, mdl, stopServer, err := localServer(ctx, *provider, *baseURL, *model, stdout)
	if err != nil {
		return err
	}
	defer stopServer()
	var p *summarizer.LocalProvider
	if *provider == "omlx" {
		p, err = summarizer.NewOMLXProvider(mdl, url)
	} else {
		p, err = summarizer.NewOllamaProvider(mdl, url)
	}
	if err != nil {
		return err
	}
	defer p.Close()
	select {
	case <-p.ReadyDone():
	case <-time.After(*readyTimeout):
		return fmt.Errorf("モデルの準備が %v 以内に終わりませんでした", *readyTimeout)
	case <-ctx.Done():
		return ctx.Err()
	}
	if state, err := p.Readiness(); state != "ready" {
		return fmt.Errorf("要約モデルを準備できません: %v", err)
	}

	var keys []boardKey
	for _, f := range targets {
		t, err := replay.ReadTranscript(f.Transcript)
		if err != nil {
			return err
		}
		var history []replay.Version
		if f.History != "" {
			if history, err = replay.ReadHistory(f.History); err != nil {
				return err
			}
		}
		run, err := replay.ReplayBoard(ctx, t, history, replay.BoardOptions{Provider: p, Config: summarizer.DefaultConfig()})
		if err != nil {
			return err
		}
		id := replay.BlindID(f.ID())
		if err := writeJSON(filepath.Join(o, "board-"+id+".json"), run); err != nil {
			return err
		}
		key := boardKey{Blind: id, Meeting: f.ID(), Mode: run.Mode, Partial: run.Partial, Model: mdl}
		key.Comparable, key.Reason = run.Comparable()
		pairPath := filepath.Join(o, "board-pair-"+id+".md")
		if key.Comparable {
			var pair string
			pair, key.AIsLocal = replay.BlindPair(f.ID(), run)
			if err := os.WriteFile(pairPath, []byte(pair), 0o600); err != nil {
				return err
			}
		} else if err := os.Remove(pairPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			// 同じ出力先の前回の比較用ファイルを残すと、採点対象外の会議が採点されてしまう。
			return fmt.Errorf("remove stale %s: %w", pairPath, err)
		}
		keys = append(keys, key)
		st := run.Summarize()
		fmt.Fprintf(stdout, "%s: mode=%s lines=%d steps=%d failed=%d unapplied=%d partial=%t comparable=%t | call ms p50=%.0f p95=%.0f max=%.0f | final ms=%.0f | chars local=%d ref=%d\n",
			id, run.Mode, run.Lines, st.Steps, st.Failed, st.Unapplied, run.Partial, key.Comparable, st.CallP50MS, st.CallP95MS, st.CallMaxMS, st.FinalMS, st.LocalChars, st.RefChars)
		if !key.Comparable {
			fmt.Fprintf(stdout, "  比較不能 (比較用ファイルは作りません): %s\n", key.Reason)
		}
	}
	label := *split
	if label == "" {
		label = replay.BlindID(targets[0].ID())
	}
	keyPath := filepath.Join(o, "board-key-"+label+".json")
	if err := writeJSON(keyPath, keys); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "比較用: %s/board-pair-*.md (正解は %s。採点が終わるまで開かない。中身は外へ出さない)\n", o, filepath.Base(keyPath))
	return nil
}
