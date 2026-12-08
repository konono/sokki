package eval

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Item は採点対象の 1 発話。
type Item struct {
	ID        string
	AudioPath string
	Reference string
}

// LoadFLEURS は google/fleurs の 1 split (例: ja_jp の test) を読む。
//
// dir には <split>.tsv と、音声を展開した <split>/ ディレクトリを置く。
// TSV の列は id, ファイル名, 原文, 正規化文, 文字列, サンプル数, 性別。
// 正解には句読点付きの原文 (3 列目) を使い、採点時に Normalize で揃える。
func LoadFLEURS(dir, split string) ([]Item, error) {
	path := filepath.Join(dir, split+".tsv")
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("FLEURS の TSV を開けません: %w", err)
	}
	defer f.Close()
	var items []Item
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for line := 1; sc.Scan(); line++ {
		cols := strings.Split(sc.Text(), "\t")
		if len(cols) < 3 {
			return nil, fmt.Errorf("%s:%d: 列が足りません", path, line)
		}
		name := filepath.Base(cols[1])
		if name != cols[1] || !strings.HasSuffix(name, ".wav") {
			return nil, fmt.Errorf("%s:%d: 音声ファイル名が不正です: %q", path, line, cols[1])
		}
		items = append(items, Item{
			ID:        strings.TrimSuffix(name, ".wav"),
			AudioPath: filepath.Join(dir, split, name),
			Reference: cols[2],
		})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%s に発話がありません", path)
	}
	return items, nil
}

// LoadManifest は「音声パス<TAB>正解テキスト」の TSV を読む。
// 相対パスはマニフェストのディレクトリ基準で解決する。空行と # 始まりは無視する。
func LoadManifest(path string) ([]Item, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("マニフェストを開けません: %w", err)
	}
	defer f.Close()
	base := filepath.Dir(path)
	var items []Item
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for line := 1; sc.Scan(); line++ {
		text := sc.Text()
		if strings.TrimSpace(text) == "" || strings.HasPrefix(text, "#") {
			continue
		}
		audio, ref, ok := strings.Cut(text, "\t")
		if !ok || audio == "" {
			return nil, fmt.Errorf("%s:%d: 「音声パス<TAB>正解」の形式ではありません", path, line)
		}
		if !filepath.IsAbs(audio) {
			audio = filepath.Join(base, audio)
		}
		items = append(items, Item{
			ID:        fmt.Sprintf("%d:%s", line, filepath.Base(audio)),
			AudioPath: audio,
			Reference: ref,
		})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%s に発話がありません", path)
	}
	return items, nil
}
