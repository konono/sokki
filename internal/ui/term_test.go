package ui

import (
	"os"
	"testing"
)

// リダイレクト先 (NUL・/dev/null、パイプ、ファイル) は端末ではない。
func TestIsTerminalRejectsRedirects(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	f, err := os.CreateTemp(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for name, file := range map[string]*os.File{"null": null, "pipe-r": r, "pipe-w": w, "file": f} {
		if IsTerminal(file.Fd()) {
			t.Errorf("%s を端末と判定した", name)
		}
	}
}
