package transcript

import "testing"

func TestReplacerApply(t *testing.T) {
	r, err := NewReplacer([]Replacement{
		{From: "クバネティス", To: "Kubernetes"},
		{From: "クバネティスクラスタ", To: "Kubernetes クラスタ"}, // 長い方が優先
		{From: "オープンシフト", To: "OpenShift"},
		{From: "OpenShift", To: "OCP"}, // 置換後の文字列は再置換しない
		{From: "えーと、", To: ""},         // 削除にも使える
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"クバネティスクラスタを更新します": "Kubernetes クラスタを更新します",
		"クバネティスの話":         "Kubernetesの話",
		"えーと、オープンシフトで":     "OpenShiftで",
		"OpenShift と書いた":   "OCP と書いた",
		"関係ない文":            "関係ない文",
		"":                 "",
	}
	for in, want := range cases {
		if got := r.Apply(in); got != want {
			t.Errorf("Apply(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReplacerNilAndValidation(t *testing.T) {
	r, err := NewReplacer(nil)
	if err != nil || r != nil {
		t.Fatalf("empty dictionary must give nil replacer: %v %v", r, err)
	}
	if got := r.Apply("そのまま"); got != "そのまま" {
		t.Fatalf("nil replacer must not change text: %q", got)
	}
	if _, err := NewReplacer([]Replacement{{From: " ", To: "x"}}); err == nil {
		t.Fatal("blank from must be rejected")
	}
	if _, err := NewReplacer([]Replacement{{From: "a", To: "b"}, {From: "a", To: "c"}}); err == nil {
		t.Fatal("duplicate from must be rejected")
	}
}
