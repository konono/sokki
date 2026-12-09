package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func tarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// fakeGitHub は GitHub API とリリースの配布物を返す。
type fakeGitHub struct {
	tag       string
	assets    map[string][]byte // 名前 → 内容
	sums      string            // checksums.txt (空なら assets から作る、"-" なら置かない)
	apiStatus int
	requests  []string
}

func (f *fakeGitHub) start(t *testing.T) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests = append(f.requests, r.URL.Path)
		if r.Header.Get("User-Agent") == "" {
			http.Error(w, "no UA", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/repos/konono/sokki/releases/latest" {
			if f.apiStatus != 0 {
				w.WriteHeader(f.apiStatus)
				return
			}
			type asset struct {
				Name string `json:"name"`
				URL  string `json:"browser_download_url"`
			}
			rel := struct {
				TagName string  `json:"tag_name"`
				Assets  []asset `json:"assets"`
			}{TagName: f.tag}
			for name := range f.assets {
				rel.Assets = append(rel.Assets, asset{name, srv.URL + "/dl/" + name})
			}
			if f.sums != "-" {
				rel.Assets = append(rel.Assets, asset{"checksums.txt", srv.URL + "/dl/checksums.txt"})
			}
			_ = json.NewEncoder(w).Encode(rel)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/dl/")
		if name == "checksums.txt" {
			sums := f.sums
			if sums == "" {
				for n, data := range f.assets {
					sums += fmt.Sprintf("%s  %s\n", sha(data), n)
				}
			}
			_, _ = w.Write([]byte(sums))
			return
		}
		data, ok := f.assets[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// installed は今の実行ファイルの代わりに置くファイル。
func installed(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sokki")
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func newTestUpdater(srv *httptest.Server, current, goos, goarch, exec string) (*Updater, *bytes.Buffer) {
	var out bytes.Buffer
	return &Updater{
		Client: srv.Client(), APIBase: srv.URL, CurrentVersion: current,
		GOOS: goos, GOARCH: goarch, ExecPath: exec, Out: &out,
	}, &out
}

func TestUpdateReplacesBinary(t *testing.T) {
	gh := &fakeGitHub{tag: "v0.3.0", assets: map[string][]byte{
		"sokki_darwin_arm64.tar.gz": tarGz(t, map[string][]byte{"README.md": []byte("readme"), "sokki": []byte("NEW")}),
		"sokki_darwin_amd64.tar.gz": tarGz(t, map[string][]byte{"sokki": []byte("WRONG ARCH")}),
	}}
	srv := gh.start(t)
	exe := installed(t, "OLD")
	u, out := newTestUpdater(srv, "0.2.0", "darwin", "arm64", exe)
	res, err := u.Run(context.Background())
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !res.Updated || res.Latest != "0.3.0" || res.Path != exe {
		t.Fatalf("res = %+v", res)
	}
	if got, _ := os.ReadFile(exe); string(got) != "NEW" {
		t.Fatalf("入れ替わっていない: %q", got)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(exe); fi.Mode().Perm()&0o100 == 0 {
			t.Fatalf("実行権が無い: %v", fi.Mode())
		}
	}
	if !strings.Contains(out.String(), "0.2.0 → 0.3.0") {
		t.Fatalf("出力: %s", out)
	}
	// 一時ファイルを残さない。
	entries, _ := os.ReadDir(filepath.Dir(exe))
	if len(entries) != 1 {
		t.Fatalf("余計なファイルが残った: %v", entries)
	}
}

func TestUpdateAlreadyLatest(t *testing.T) {
	for _, current := range []string{"0.3.0", "0.4.0"} {
		gh := &fakeGitHub{tag: "v0.3.0", assets: map[string][]byte{"sokki_darwin_arm64.tar.gz": tarGz(t, map[string][]byte{"sokki": []byte("NEW")})}}
		srv := gh.start(t)
		exe := installed(t, "OLD")
		u, out := newTestUpdater(srv, current, "darwin", "arm64", exe)
		res, err := u.Run(context.Background())
		if err != nil || res.Updated || res.Newer {
			t.Fatalf("current=%s res=%+v err=%v", current, res, err)
		}
		if got, _ := os.ReadFile(exe); string(got) != "OLD" {
			t.Fatalf("入れ替えてしまった")
		}
		if !strings.Contains(out.String(), "最新版です") {
			t.Fatalf("出力: %s", out)
		}
		for _, p := range gh.requests {
			if strings.HasPrefix(p, "/dl/") {
				t.Fatalf("最新なのに配布物を取得した: %v", gh.requests)
			}
		}
	}
}

// --check は新しい版を知らせるだけで、取得も入れ替えもしない。
func TestUpdateCheckOnly(t *testing.T) {
	gh := &fakeGitHub{tag: "v0.3.0", assets: map[string][]byte{"sokki_darwin_arm64.tar.gz": tarGz(t, map[string][]byte{"sokki": []byte("NEW")})}}
	srv := gh.start(t)
	exe := installed(t, "OLD")
	if err := os.WriteFile(exe+".old", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	u, out := newTestUpdater(srv, "0.2.0", "darwin", "arm64", exe)
	u.CheckOnly = true
	res, err := u.Run(context.Background())
	if err != nil || !res.Newer || res.Updated {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "OLD" {
		t.Fatalf("--check で入れ替えた")
	}
	if _, err := os.Stat(exe + ".old"); err != nil {
		t.Fatalf("--check でファイルを消した")
	}
	if !strings.Contains(out.String(), "新しい版があります: 0.2.0 → 0.3.0") {
		t.Fatalf("出力: %s", out)
	}
	if len(gh.requests) != 1 {
		t.Fatalf("API 以外も取得した: %v", gh.requests)
	}
}

// SHA-256 が合わない・checksums.txt に無い・checksums.txt が無いときは入れ替えない。
func TestUpdateRefusesUnverifiedArchive(t *testing.T) {
	archive := tarGz(t, map[string][]byte{"sokki": []byte("NEW")})
	for name, sums := range map[string]string{
		"不一致":    sha([]byte("other")) + "  sokki_darwin_arm64.tar.gz\n",
		"記載なし":   sha(archive) + "  sokki_darwin_amd64.tar.gz\n",
		"ファイル無し": "-",
	} {
		t.Run(name, func(t *testing.T) {
			gh := &fakeGitHub{tag: "v0.3.0", sums: sums, assets: map[string][]byte{"sokki_darwin_arm64.tar.gz": archive}}
			srv := gh.start(t)
			exe := installed(t, "OLD")
			u, _ := newTestUpdater(srv, "0.2.0", "darwin", "arm64", exe)
			_, err := u.Run(context.Background())
			if err == nil || !strings.Contains(err.Error(), "中止しました") {
				t.Fatalf("err = %v", err)
			}
			if got, _ := os.ReadFile(exe); string(got) != "OLD" {
				t.Fatalf("照合できないのに入れ替えた")
			}
		})
	}
}

func TestUpdateNoAssetForPlatform(t *testing.T) {
	gh := &fakeGitHub{tag: "v0.3.0", assets: map[string][]byte{"sokki_darwin_arm64.tar.gz": tarGz(t, map[string][]byte{"sokki": []byte("NEW")})}}
	srv := gh.start(t)
	u, _ := newTestUpdater(srv, "0.2.0", "windows", "amd64", installed(t, "OLD"))
	_, err := u.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "windows/amd64 向けの配布物がありません") {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateArchiveWithoutBinary(t *testing.T) {
	gh := &fakeGitHub{tag: "v0.3.0", assets: map[string][]byte{"sokki_darwin_arm64.tar.gz": tarGz(t, map[string][]byte{"README.md": []byte("x")})}}
	srv := gh.start(t)
	exe := installed(t, "OLD")
	u, _ := newTestUpdater(srv, "0.2.0", "darwin", "arm64", exe)
	if _, err := u.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "sokki が入っていません") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "OLD" {
		t.Fatalf("入れ替えた")
	}
}

func TestUpdateAPIErrors(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusForbidden:           "利用回数の上限",
		http.StatusNotFound:            "リリースが見つかりません",
		http.StatusInternalServerError: "HTTP 500",
	} {
		gh := &fakeGitHub{apiStatus: status}
		srv := gh.start(t)
		u, _ := newTestUpdater(srv, "0.2.0", "darwin", "arm64", installed(t, "OLD"))
		if _, err := u.Run(context.Background()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("status=%d err=%v", status, err)
		}
	}
}

// Windows は zip から sokki.exe を取り出し、旧版を退避してから置く。前回の .old は片付ける。
func TestUpdateWindowsZip(t *testing.T) {
	gh := &fakeGitHub{tag: "v0.3.0", assets: map[string][]byte{
		"sokki_windows_amd64.zip": zipArchive(t, map[string][]byte{"README.md": []byte("x"), "sokki.exe": []byte("NEW")}),
	}}
	srv := gh.start(t)
	exe := installed(t, "OLD")
	if err := os.WriteFile(exe+".old", []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	u, _ := newTestUpdater(srv, "0.2.0", "windows", "amd64", exe)
	if _, err := u.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "NEW" {
		t.Fatalf("入れ替わっていない: %q", got)
	}
	// このテストは実行中のファイルではないので、退避した旧版も消せる。
	if _, err := os.Stat(exe + ".old"); err == nil {
		t.Fatalf(".old が残った")
	}
}

// 書き込めない場所では、今の実行ファイルを残して対処を示す。
func TestUpdateUnwritableDir(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("権限で書き込みを止められない環境")
	}
	gh := &fakeGitHub{tag: "v0.3.0", assets: map[string][]byte{"sokki_darwin_arm64.tar.gz": tarGz(t, map[string][]byte{"sokki": []byte("NEW")})}}
	srv := gh.start(t)
	exe := installed(t, "OLD")
	dir := filepath.Dir(exe)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	u, _ := newTestUpdater(srv, "0.2.0", "darwin", "arm64", exe)
	_, err := u.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "書き込めません") || !strings.Contains(err.Error(), "対処:") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "OLD" {
		t.Fatalf("壊れた: %q", got)
	}
}

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"0.3.0", "0.2.0", true},
		{"v1.0.0", "0.9.9", true},
		{"0.10.0", "0.9.0", true},
		{"0.2.1", "0.2.0", true},
		{"0.2.0", "0.2.0", false},
		{"0.2.0", "0.3.0", false},
	}
	for _, c := range cases {
		if got, err := isNewer(c.latest, c.current); err != nil || got != c.want {
			t.Errorf("isNewer(%s, %s) = %v, %v", c.latest, c.current, got, err)
		}
	}
	for _, bad := range [][2]string{{"0.3", "0.2.0"}, {"0.3.0", "dev"}, {"0.3.0-rc1", "0.2.0"}} {
		if _, err := isNewer(bad[0], bad[1]); err == nil {
			t.Errorf("isNewer(%s, %s) が通った", bad[0], bad[1])
		}
	}
}

func TestAssetName(t *testing.T) {
	if got := assetName("darwin", "arm64"); got != "sokki_darwin_arm64.tar.gz" {
		t.Error(got)
	}
	if got := assetName("windows", "amd64"); got != "sokki_windows_amd64.zip" {
		t.Error(got)
	}
}

// Windows 以外では <実行ファイル>.old に触れない (利用者が置いた控えかもしれない)。
// 最新のとき・API が失敗したとき・入れ替えたとき、のどれでも残る。
func TestUpdateKeepsOldFileOutsideWindows(t *testing.T) {
	archive := tarGz(t, map[string][]byte{"sokki": []byte("NEW")})
	for name, tc := range map[string]struct {
		gh      *fakeGitHub
		current string
	}{
		"最新":    {&fakeGitHub{tag: "v0.3.0", assets: map[string][]byte{"sokki_darwin_arm64.tar.gz": archive}}, "0.3.0"},
		"API失敗": {&fakeGitHub{apiStatus: http.StatusInternalServerError}, "0.2.0"},
		"入れ替え":  {&fakeGitHub{tag: "v0.3.0", assets: map[string][]byte{"sokki_darwin_arm64.tar.gz": archive}}, "0.2.0"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := tc.gh.start(t)
			exe := installed(t, "OLD")
			if err := os.WriteFile(exe+".old", []byte("backup"), 0o644); err != nil {
				t.Fatal(err)
			}
			u, _ := newTestUpdater(srv, tc.current, "darwin", "arm64", exe)
			_, _ = u.Run(context.Background())
			if got, err := os.ReadFile(exe + ".old"); err != nil || string(got) != "backup" {
				t.Fatalf(".old が消えた・変わった: %q %v", got, err)
			}
		})
	}
}
