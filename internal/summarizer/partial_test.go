package summarizer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const topicBoard = "前置きの行\n\n■ 話題A\n・A1 である。\n・A2 である。\n\n■ 話題B\n・B1 である。\n・B2 である。\n\n■ 話題C\n・C1 である。\n・C2 (聞き取り不明瞭) である。"

func TestSplitEditableKeepsLastTwoTopics(t *testing.T) {
	frozen, edit := splitEditable(topicBoard)
	if len(frozen) != 2 || len(edit) != 2 {
		t.Fatalf("frozen=%d edit=%d", len(frozen), len(edit))
	}
	if frozen[0].heading || frozen[0].text != "前置きの行" {
		t.Fatalf("見出しの無い前置きがブロックにならない: %+v", frozen[0])
	}
	if !strings.HasPrefix(edit[0].text, "■ 話題B") || !strings.HasPrefix(edit[1].text, "■ 話題C") {
		t.Fatalf("edit = %+v", edit)
	}
	if f, e := splitEditable("■ 話題A\n・A1"); f != nil || len(e) != 1 {
		t.Fatalf("話題が 2 個以下なら全部を編集中にする: %v %v", f, e)
	}
	if f, e := splitEditable(""); f != nil || len(e) != 0 {
		t.Fatalf("空のボード: %v %v", f, e)
	}
}

func TestApplyTopicReplyMergesAfterFrozen(t *testing.T) {
	out, err := applyTopicReply(topicBoard, topicReply{
		Title: " 会議 ", Topic: " 話題D ",
		Sections: []topicSection{
			{Heading: "■ 話題B", Items: []string{"・B1 である。", "B2 である。", "  "}},
			{Heading: "話題C", Items: []string{"C1 である。", "C2 である。"}},
			{Heading: "話題D", Items: []string{"D1 である。"}},
			{Heading: "  ", Items: []string{"見出しなし"}},
			{Heading: "項目なし", Items: nil},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "前置きの行\n\n■ 話題A\n・A1 である。\n・A2 である。\n\n■ 話題B\n・B1 である。\n・B2 である。\n\n■ 話題C\n・C1 である。\n・C2 である。\n\n■ 話題D\n・D1 である。"
	if out.Summary != want {
		t.Fatalf("summary:\n%s\nwant:\n%s", out.Summary, want)
	}
	if out.Title != "会議" || out.Topic != "話題D" {
		t.Fatalf("title/topic = %q/%q", out.Title, out.Topic)
	}
}

func TestApplyTopicReplyCorrectsOnlyExactFrozenItems(t *testing.T) {
	secs := []topicSection{{Heading: "話題B", Items: []string{"B1", "B2"}}, {Heading: "話題C", Items: []string{"C1", "C2"}}}
	out, err := applyTopicReply(topicBoard, topicReply{
		Sections: secs,
		Corrections: []topicCorrection{
			{Old: "・A2 である。", New: "・A2 は訂正済みである。"},
			{Old: "存在しない項目", New: "置き換えてはいけない"},
			{Old: "B1 である。", New: "編集中の話題は訂正の対象外"},
			{Old: "A1 である。", New: ""},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Summary, "・A2 は訂正済みである。") || strings.Contains(out.Summary, "・A2 である。") {
		t.Fatalf("完全一致した項目が訂正されない:\n%s", out.Summary)
	}
	for _, bad := range []string{"置き換えてはいけない", "編集中の話題は訂正の対象外"} {
		if strings.Contains(out.Summary, bad) {
			t.Fatalf("一致しない訂正が入った:\n%s", out.Summary)
		}
	}
	if !strings.Contains(out.Summary, "・A1 である。") {
		t.Fatalf("空の訂正で項目が消えた:\n%s", out.Summary)
	}
}

func TestApplyTopicReplyRejectsShrinkAndEmpty(t *testing.T) {
	if _, err := applyTopicReply(topicBoard, topicReply{Sections: []topicSection{{Heading: "話題C", Items: []string{"C1"}}}}); err == nil {
		t.Fatal("4 項目 → 1 項目の応答を反映した")
	}
	if _, err := applyTopicReply(topicBoard, topicReply{Sections: []topicSection{{Heading: "話題B", Items: []string{"B1"}}, {Heading: "話題C", Items: []string{"C1"}}}}); err != nil {
		t.Fatalf("半分までの減少は統合として受け入れる: %v", err)
	}
	if _, err := applyTopicReply(topicBoard, topicReply{Sections: []topicSection{{Heading: "", Items: []string{"x"}}}}); err == nil {
		t.Fatal("話題の無い応答を反映した")
	}
	out, err := applyTopicReply("", topicReply{Sections: []topicSection{{Heading: "最初", Items: []string{"一つ目"}}}})
	if err != nil || out.Summary != "■ 最初\n・一つ目" {
		t.Fatalf("空のボードへの最初の話題: %q %v", out.Summary, err)
	}
}

func TestParseReplyTopicThroughEnvelope(t *testing.T) {
	in := Input{TopicUpdate: true, Summary: "■ 話題A\n・A1"}
	raw := `{"type":"result","is_error":false,"result":"{\"title\":\"t\",\"topic\":\"p\",\"sections\":[{\"heading\":\"話題A\",\"items\":[\"A1\",\"A2\"]}],\"corrections\":[]}"}`
	out, err := parseReply(in, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if out.Summary != "■ 話題A\n・A1\n・A2" || out.Title != "t" || out.Topic != "p" {
		t.Fatalf("out = %+v", out)
	}
	if _, err := parseReply(in, []byte(`{"type":"result","is_error":true,"result":"boom"}`)); err == nil {
		t.Fatal("エラーの包みを受け入れた")
	}
}

func TestTopicPromptPlacesFrozenAndEditable(t *testing.T) {
	p := BuildPrompt(Input{
		TopicUpdate: true, Title: "会議", Topic: "話題C", Summary: strings.Replace(topicBoard, "A2 である。", "A2 (表記要確認) である。", 1) + "\n\n■ 話題D\n・(表記要確認) D1",
		NewLines: []Line{{At: "10:00:00", Text: "new line"}},
	})
	fz := strings.Index(p, "## 確定した話題")
	ed := strings.Index(p, "## 編集中の話題")
	nl := strings.Index(p, "## 新しい発言")
	if fz < 0 || ed < fz || nl < ed {
		t.Fatalf("セクションの順序が違う: %d %d %d", fz, ed, nl)
	}
	frozen, edit := p[fz:ed], p[ed:nl]
	if !strings.Contains(frozen, "■ 話題B") || strings.Contains(frozen, "■ 話題C") {
		t.Fatalf("確定した話題:\n%s", frozen)
	}
	if !strings.Contains(edit, "■ 話題C") || !strings.Contains(edit, "■ 話題D") {
		t.Fatalf("編集中の話題:\n%s", edit)
	}
	// 確定した話題の印は 話題A の 1 個 (編集中の 話題C・話題D の印は数えない)。
	if !strings.Contains(p, "すでに 1 個あります") || !strings.Contains(p, "残り 4 個まで") {
		t.Fatal("印の数が確定した話題から数えられていない")
	}
	if !strings.Contains(p[nl:], "[10:00:00] new line") {
		t.Fatal("新しい発言が入っていない")
	}
	if strings.Contains(p, "最後の更新") {
		t.Fatal("Final でないのに最後の更新の指示がある")
	}
	if !strings.Contains(BuildPrompt(Input{TopicUpdate: true, Final: true}), "最後の更新") {
		t.Fatal("Final の指示が無い")
	}
	empty := BuildPrompt(Input{TopicUpdate: true})
	if !strings.Contains(empty, "(なし)") || !strings.Contains(empty, "最初の話題を作ってください") {
		t.Fatal("空のボードの表示")
	}
}

func TestTopicPromptMarkRestNeverNegative(t *testing.T) {
	board := strings.Repeat("■ 話題\n・x (聞き取り不明瞭) (表記要確認)\n\n", 5) + "■ 末尾1\n・a\n\n■ 末尾2\n・b"
	p := BuildPrompt(Input{TopicUpdate: true, Summary: board})
	if !strings.Contains(p, "すでに 10 個あります") || !strings.Contains(p, "残り 0 個まで") {
		t.Fatal("印の上限を超えたときの残り")
	}
}

func TestTopicPromptRevisionDiffersFromWhole(t *testing.T) {
	if TopicPromptRevision() == PromptRevision() || TopicPromptRevision() == "" {
		t.Fatal("方式ごとの文面のハッシュが区別されない")
	}
}

func TestOMLXProviderTopicUpdate(t *testing.T) {
	reply := `{"title":"会議","topic":"","sections":[{"heading":"話題B","items":["B1","B2"]},{"heading":"話題C","items":["C1","C2","C3"]}],"corrections":[]}`
	f := newFakeOMLX(t, boardReply(reply, "stop"))
	p, err := NewOMLXProvider("glimmer", f.baseURL())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	readyProvider(t, p)
	in := sampleInput()
	in.TopicUpdate, in.Summary = true, topicBoard
	out, err := p.Summarize(context.Background(), in)
	if err != nil {
		t.Fatalf("topic が空でも今の話題だけ更新する方式では受け入れる: %v", err)
	}
	if !strings.HasPrefix(out.Summary, "前置きの行\n\n■ 話題A") || !strings.HasSuffix(out.Summary, "・C3") {
		t.Fatalf("summary:\n%s", out.Summary)
	}
	reqs := f.requests()
	rf, _ := reqs[len(reqs)-1]["response_format"].(map[string]any)
	js, _ := rf["json_schema"].(map[string]any)
	schema, _ := js["schema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	if _, ok := props["sections"]; !ok {
		t.Fatalf("今の話題だけ更新する方式の schema が渡されていない: %v", schema)
	}
}

func TestOllamaProviderTopicUpdate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		msgs, _ := body["messages"].([]any)
		reply := map[string]any{"model": "gemma", "done": true, "done_reason": "load", "message": map[string]string{"content": ""}}
		if len(msgs) > 0 {
			format, _ := body["format"].(map[string]any)
			props, _ := format["properties"].(map[string]any)
			if _, ok := props["sections"]; !ok {
				http.Error(w, "topic update must send the topic schema", 400)
				return
			}
			reply["done_reason"] = "stop"
			reply["message"] = map[string]string{"content": `{"title":"t","topic":"a","sections":[{"heading":"h","items":["x"]}],"corrections":[]}`}
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))
	defer srv.Close()
	p, err := NewOllamaProvider("gemma", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	readyProvider(t, p)
	in := sampleInput()
	in.TopicUpdate = true
	out, err := p.Summarize(context.Background(), in)
	if err != nil || out.Summary != "■ h\n・x" {
		t.Fatalf("out = %+v, err = %v", out, err)
	}
}

// 応答が編集中の話題を落としたり、確定した話題を返したりしたら、実際の読み取り経路で弾くこと。
func TestParseReplyTopicRejectsDroppedOrDuplicatedTopics(t *testing.T) {
	in := Input{TopicUpdate: true, Summary: topicBoard}
	cases := []struct {
		name, reply, want string
	}{
		{"編集中の古い話題を落とす (合計の項目数は保つ)",
			`{"title":"","topic":"","sections":[{"heading":"話題C","items":["C1","C2","C3","C4"]}],"corrections":[]}`, "話題B"},
		{"編集中の古い話題を改名する",
			`{"title":"","topic":"","sections":[{"heading":"別名","items":["B1","B2"]},{"heading":"話題C","items":["C1","C2"]}],"corrections":[]}`, "話題B"},
		{"今の話題を落として新しい見出しも無い",
			`{"title":"","topic":"","sections":[{"heading":"話題B","items":["B1","B2","C1","C2"]}],"corrections":[]}`, "話題C"},
		{"確定した話題を再出力する",
			`{"title":"","topic":"","sections":[{"heading":"話題A","items":["A1","A2"]},{"heading":"話題B","items":["B1","B2"]},{"heading":"話題C","items":["C1","C2"]}],"corrections":[]}`, "話題A"},
		{"■ 付きの見出しで確定した話題を再出力する",
			`{"title":"","topic":"","sections":[{"heading":"話題B","items":["B1","B2"]},{"heading":"話題C","items":["C1","C2"]},{"heading":"■ 話題A","items":["A3","A4"]}],"corrections":[]}`, "話題A"},
	}
	for _, c := range cases {
		_, err := parseReply(in, []byte(c.reply))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want 「%s」", c.name, err, c.want)
		}
	}
}

// 今の話題 (最後) は、区切り直しによる改名・分割を受け入れること。
func TestParseReplyTopicAcceptsSplitOfCurrentTopic(t *testing.T) {
	in := Input{TopicUpdate: true, Summary: topicBoard}
	reply := `{"title":"t","topic":"p","sections":[{"heading":"話題B","items":["B1","B2"]},{"heading":"話題C前半","items":["C1"]},{"heading":"話題C後半","items":["C2","C3"]}],"corrections":[]}`
	out, err := parseReply(in, []byte(reply))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.Summary, "■ 話題C前半\n・C1\n\n■ 話題C後半\n・C2\n・C3") || strings.Count(out.Summary, "■ 話題A") != 1 {
		t.Fatalf("summary:\n%s", out.Summary)
	}
}
