package update

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 実際の GitHub Releases から取得して入れ替える (ネットワークを使うため既定では動かさない)。
//
//	SOKKI_E2E_UPDATE=1 go test ./internal/update -run E2E -v
func TestE2EUpdateFromGitHubReleases(t *testing.T) {
	if os.Getenv("SOKKI_E2E_UPDATE") != "1" {
		t.Skip("SOKKI_E2E_UPDATE=1 のときだけ実行する")
	}
	exe := filepath.Join(t.TempDir(), "sokki")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := os.WriteFile(exe, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	u := New("0.0.1", &out)
	u.ExecPath = exe
	res, err := u.Run(context.Background())
	t.Log(out.String())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated {
		t.Fatalf("入れ替わっていない: %+v", res)
	}
	got, err := exec.Command(exe, "version").Output()
	if err != nil {
		t.Fatalf("入れ替えた sokki が動かない: %v", err)
	}
	if want := "sokki " + res.Latest; strings.TrimSpace(string(got)) != want {
		t.Fatalf("version = %q, want %q", got, want)
	}
}
