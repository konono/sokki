package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 成果物の公開手順。
//
// 処理中は <name>.partial.* に書き、全て閉じ終えてから最終名に入れ替える。
// 複数の成果物を一組として切り替えるため、次の順で行う。
//
//  1. 記録を publishing にし、各成果物の最終名と退避先 (旧版があれば
//     世代固有の <final>.sokki-old-<runID>) を書いておく。
//  2. 旧版を退避先へ移し、partial を最終名へ移す。前回だけにあった成果物
//     (前回は要約あり等) も退避する。
//  3. 記録を done にする。
//  4. 退避した旧版を消す。
//
// 2 か 3 で失敗したら、その場で旧版へ戻す。プロセスが途中で止まった場合は
// 記録が publishing のまま残るので、次回の処理の最初に recoverPublishing で戻す。
// 処理を飛ばすのは done の記録だけなので、途中の状態を誤って飛ばすことはない。

// publishOutputs は partials (partial のパス → 最終名) を公開し、記録を done にする。
func publishOutputs(store *manifestStore, key string, done *jobEntry, partials map[string]string) error {
	dir := store.dir
	prev := store.get(key)
	runID := strconv.FormatInt(time.Now().UnixNano(), 36)

	finals := map[string]string{} // 最終名 → partial のパス
	var order []string
	for partial, final := range partials {
		finals[final] = partial
		order = append(order, final)
	}
	sort.Strings(order)
	if prev != nil && prev.Status == jobDone {
		for _, f := range prev.Outputs {
			if _, ok := finals[f]; !ok {
				order = append(order, f) // 今回は作らない旧版の成果物
			}
		}
	}

	// 退避・置き換えてよいのは、記録上このジョブが公開した成果物だけ。
	// それ以外の同名ファイルがあれば、何にも触れずに中止する (利用者のファイルを守る)。
	owned := ownedOutputs(prev)
	items := make([]publishItem, 0, len(order))
	for _, f := range order {
		it := publishItem{Final: f}
		if exists(filepath.Join(dir, f)) {
			if !containsStr(owned, f) {
				return fmt.Errorf("%s が既にあるため上書きせず中止しました (成果物は .partial のまま残しました)", f)
			}
			it.Backup = f + ".sokki-old-" + runID
		}
		items = append(items, it)
	}

	pending := *done
	pending.Status = jobPublishing
	pending.Publish = items
	pending.Prev = prev
	if err := store.put(key, &pending); err != nil {
		return fmt.Errorf("処理済みの記録を更新できません (成果物は .partial のまま残しました): %w", err)
	}

	type step struct {
		item      publishItem
		movedOld  bool
		placedNew bool
	}
	var steps []step
	rollback := func(cause error) error {
		var problems []string
		for i := len(steps) - 1; i >= 0; i-- {
			s := steps[i]
			final := filepath.Join(dir, s.item.Final)
			if s.placedNew {
				if err := renameFile(final, finals[s.item.Final]); err != nil {
					problems = append(problems, err.Error())
				}
			}
			if s.movedOld {
				if err := renameFile(filepath.Join(dir, s.item.Backup), final); err != nil {
					problems = append(problems, err.Error())
				}
			}
		}
		if len(problems) == 0 {
			if err := store.put(key, prev); err != nil {
				problems = append(problems, "記録を戻せません: "+err.Error())
			}
		}
		if len(problems) > 0 {
			return fmt.Errorf("%w (旧版へ戻せなかった項目があります。次回の実行で戻します: %s)", cause, strings.Join(problems, "; "))
		}
		return fmt.Errorf("%w (旧版に戻しました)", cause)
	}

	for _, it := range items {
		s := step{item: it}
		final := filepath.Join(dir, it.Final)
		if it.Backup != "" {
			if err := renameFile(final, filepath.Join(dir, it.Backup)); err != nil {
				steps = append(steps, s)
				return rollback(fmt.Errorf("旧版を退避できません: %w", err))
			}
			s.movedOld = true
		}
		if partial, ok := finals[it.Final]; ok {
			if err := renameFile(partial, final); err != nil {
				steps = append(steps, s)
				return rollback(fmt.Errorf("成果物を公開できません: %w", err))
			}
			s.placedNew = true
		}
		steps = append(steps, s)
	}

	final := *done
	final.Status = jobDone
	final.Publish = nil
	final.Prev = nil
	final.Outputs = sortedKeys(finals)
	if err := store.put(key, &final); err != nil {
		// 記録上は publishing のまま (put はメモリ上の記録も戻す)。
		return rollback(fmt.Errorf("処理済みの記録を更新できません: %w", err))
	}
	for _, it := range items {
		if it.Backup != "" {
			_ = os.Remove(filepath.Join(dir, it.Backup))
		}
	}
	return nil
}

// recoverPublishing は公開の途中で止まった記録を、公開前の状態へ戻す。
//
//   - 退避先が残っている成果物は、最終名を消して旧版を戻す
//   - 退避先が空 (今回初めて作る成果物) は、最終名を消す
//   - 退避先が無い成果物は、旧版がまだ最終名にある (触る前に止まった)
//
// 戻し終えたら記録を前回の内容 (無ければ削除) にする。
func recoverPublishing(store *manifestStore, key string) error {
	e := store.get(key)
	if e == nil || e.Status != jobPublishing {
		return nil
	}
	dir := store.dir
	for _, it := range e.Publish {
		final := filepath.Join(dir, it.Final)
		if it.Backup == "" {
			if err := os.Remove(final); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		backup := filepath.Join(dir, it.Backup)
		if !exists(backup) {
			continue
		}
		if err := os.Remove(final); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := renameFile(backup, final); err != nil {
			return err
		}
	}
	// 止まった実行の作業用ファイルは、このジョブのものとして記録に残す
	// (記録に無いと、次回は利用者のファイルとみなして別の名前を使ってしまう)。
	restored := e.Prev
	if partials := listPartials(dir, e.Name+".partial"); len(partials) > 0 {
		var r jobEntry
		if restored != nil {
			r = *restored
		} else {
			r = jobEntry{Source: e.Source, Size: e.Size, ModTime: e.ModTime, SHA256: e.SHA256, Name: e.Name,
				Status: jobFailed, At: e.At, Error: "成果物の入れ替え中に止まりました"}
		}
		r.Partials = partials
		restored = &r
	}
	return store.put(key, restored)
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
