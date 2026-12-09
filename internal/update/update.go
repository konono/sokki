// Package update は sokki 自身を GitHub Releases の最新版に入れ替える (`sokki update`)。
//
// 手順:
//  1. GitHub API で最新リリース (下書き・プレリリースを除く) を調べ、今の版と比べる
//  2. 新しければ、この OS・CPU 向けのアーカイブ (sokki_<os>_<arch>.tar.gz、Windows は .zip) と
//     checksums.txt を取得し、アーカイブの SHA-256 を照合する (一致しなければ入れ替えない)
//  3. アーカイブから実行ファイルを取り出し、今動いている実行ファイルと同じ場所で入れ替える
//
// 入れ替えるのは実行ファイルだけで、設定ファイルや Cohere の環境には触れない。
package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	repoOwner  = "konono"
	repoName   = "sokki"
	binaryName = "sokki"

	// DefaultAPIBase は GitHub API の URL。
	DefaultAPIBase = "https://api.github.com"

	// maxArchiveSize はアーカイブ・実行ファイルとして受け付ける大きさの上限
	// (壊れた応答でメモリを使い切らないため。今の配布物は 10 MB 程度)。
	maxArchiveSize = 256 << 20
	// maxChecksumsSize は checksums.txt の大きさの上限。
	maxChecksumsSize = 1 << 20
)

// Updater は更新に使う部品。テストで差し替える。
type Updater struct {
	Client         *http.Client
	APIBase        string // GitHub API の URL (既定: DefaultAPIBase)
	CurrentVersion string
	GOOS, GOARCH   string
	// ExecPath は入れ替える実行ファイル (空なら今動いている実行ファイル)。
	ExecPath string
	// CheckOnly なら、新しい版があるかを表示するだけで入れ替えない。
	CheckOnly bool
	Out       io.Writer
}

// Result は更新の結果。
type Result struct {
	Current, Latest string
	Newer           bool   // 最新版の方が新しい
	Updated         bool   // 入れ替えた
	Path            string // 入れ替えた (入れ替える) 実行ファイル
}

// New は今の環境向けの Updater を作る。
func New(currentVersion string, out io.Writer) *Updater {
	return &Updater{
		Client:         &http.Client{Timeout: 10 * time.Minute},
		APIBase:        DefaultAPIBase,
		CurrentVersion: currentVersion,
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
		Out:            out,
	}
}

// Run は最新版を調べ、新しければ入れ替える (CheckOnly なら調べるだけ)。
func (u *Updater) Run(ctx context.Context) (Result, error) {
	res := Result{Current: u.CurrentVersion}
	path, err := u.executablePath()
	if err != nil {
		return res, fmt.Errorf("sokki の実行ファイルの場所が分かりません: %w", err)
	}
	res.Path = path
	if !u.CheckOnly && u.GOOS == "windows" {
		// 前回 Windows で入れ替えたときの旧版 (動作中で消せなかったもの) を片付ける。
		// .old を作るのは Windows だけなので、他の OS では同じ名前のファイル
		// (利用者が置いた控えなど) に触れない。
		removeOld(path)
	}

	fmt.Fprintln(u.Out, "最新版を確認しています...")
	rel, err := u.latestRelease(ctx)
	if err != nil {
		return res, err
	}
	res.Latest = strings.TrimPrefix(rel.TagName, "v")
	newer, err := isNewer(res.Latest, u.CurrentVersion)
	if err != nil {
		return res, err
	}
	res.Newer = newer
	if !newer {
		fmt.Fprintf(u.Out, "sokki %s は最新版です。\n", u.CurrentVersion)
		return res, nil
	}
	if u.CheckOnly {
		fmt.Fprintf(u.Out, "新しい版があります: %s → %s\n更新するには sokki update を実行してください。\n", u.CurrentVersion, res.Latest)
		return res, nil
	}

	name := assetName(u.GOOS, u.GOARCH)
	archiveURL, ok := rel.assetURL(name)
	if !ok {
		return res, fmt.Errorf("sokki %s には %s/%s 向けの配布物がありません (%s)", res.Latest, u.GOOS, u.GOARCH, name)
	}
	sumsURL, ok := rel.assetURL("checksums.txt")
	if !ok {
		return res, fmt.Errorf("sokki %s の配布物に checksums.txt が無いため、取得したファイルを照合できません。更新を中止しました", res.Latest)
	}

	fmt.Fprintf(u.Out, "sokki を更新します: %s → %s (%s)\n", u.CurrentVersion, res.Latest, name)
	archive, err := u.download(ctx, archiveURL, maxArchiveSize)
	if err != nil {
		return res, fmt.Errorf("%s を取得できません: %w", name, err)
	}
	sums, err := u.download(ctx, sumsURL, maxChecksumsSize)
	if err != nil {
		return res, fmt.Errorf("checksums.txt を取得できません: %w", err)
	}
	if err := verifyChecksum(archive, sums, name); err != nil {
		return res, err
	}

	exe := binaryName
	if u.GOOS == "windows" {
		exe += ".exe"
	}
	bin, err := extractBinary(archive, u.GOOS, exe)
	if err != nil {
		return res, fmt.Errorf("%s から実行ファイルを取り出せません: %w", name, err)
	}
	if err := replaceBinary(u.GOOS, path, bin); err != nil {
		return res, err
	}
	res.Updated = true
	fmt.Fprintf(u.Out, "更新しました: sokki %s → %s (%s)\n", u.CurrentVersion, res.Latest, path)
	fmt.Fprintln(u.Out, "動作中の sokki (録音中のものなど) は古い版のまま動き続けます。次に起動したときから新しい版になります。")
	return res, nil
}

// release は GitHub API のリリース情報のうち使う部分。
type release struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func (r *release) assetURL(name string) (string, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a.URL, true
		}
	}
	return "", false
}

// assetName はこの OS・CPU 向けのアーカイブ名 (.goreleaser.yml の name_template と同じ)。
func assetName(goos, goarch string) string {
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("%s_%s_%s.%s", binaryName, goos, goarch, ext)
}

func (u *Updater) latestRelease(ctx context.Context) (*release, error) {
	base := u.APIBase
	if base == "" {
		base = DefaultAPIBase
	}
	url := fmt.Sprintf("%s/repos/%s/%s/releases/latest", strings.TrimRight(base, "/"), repoOwner, repoName)
	req, err := u.newRequest(ctx, url)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := u.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("最新版を確認できません (GitHub に接続できません): %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errors.New("公開されているリリースが見つかりません")
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("最新版を確認できません (GitHub API の利用回数の上限です。しばらく待ってから実行してください): HTTP %d", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("最新版を確認できません: GitHub API が HTTP %d を返しました", resp.StatusCode)
	}
	var rel release
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxChecksumsSize)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("最新版の情報を読めません: %w", err)
	}
	if rel.TagName == "" {
		return nil, errors.New("最新版の情報に版番号がありません")
	}
	return &rel, nil
}

func (u *Updater) newRequest(ctx context.Context, url string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// GitHub API は User-Agent を必須にしている。
	req.Header.Set("User-Agent", "sokki-update/"+u.CurrentVersion)
	return req, nil
}

// download は url の内容を取得する。limit を超えたら失敗にする。
func (u *Updater) download(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := u.newRequest(ctx, url)
	if err != nil {
		return nil, err
	}
	resp, err := u.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("大きすぎます (%d バイトを超えています)", limit)
	}
	return data, nil
}

// verifyChecksum は checksums.txt ("<sha256>  <名前>" の行) にある name の値とアーカイブを照合する。
func verifyChecksum(archive, sums []byte, name string) error {
	want := ""
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("checksums.txt に %s がありません。更新を中止しました", name)
	}
	sum := sha256.Sum256(archive)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("%s の SHA-256 が checksums.txt と一致しません (取得が壊れた可能性があります)。更新を中止しました", name)
	}
	return nil
}

// extractBinary はアーカイブ (Windows は zip、それ以外は tar.gz) から実行ファイルを取り出す。
func extractBinary(archive []byte, goos, exe string) ([]byte, error) {
	var data []byte
	var err error
	if goos == "windows" {
		data, err = fromZip(archive, exe)
	} else {
		data, err = fromTarGz(archive, exe)
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%s が空です", exe)
	}
	return data, nil
}

// fromTarGz はアーカイブ直下 (または中のディレクトリ) にある exe を取り出す。
func fromTarGz(archive []byte, exe string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == exe {
			return readLimited(tr)
		}
	}
	return nil, fmt.Errorf("%s が入っていません", exe)
}

func fromZip(archive []byte, exe string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || filepath.Base(f.Name) != exe {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return readLimited(rc)
	}
	return nil, fmt.Errorf("%s が入っていません", exe)
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxArchiveSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxArchiveSize {
		return nil, errors.New("実行ファイルが大きすぎます")
	}
	return data, nil
}

// executablePath は入れ替える実行ファイル (シンボリックリンクはリンク先) を返す。
func (u *Updater) executablePath() (string, error) {
	if u.ExecPath != "" {
		return u.ExecPath, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// oldPath は Windows で入れ替えるときに旧版を退避する名前。
func oldPath(target string) string { return target + ".old" }

func removeOld(target string) {
	_ = os.Remove(oldPath(target))
}

// replaceBinary は target を data に入れ替える。
//
// 同じディレクトリの一時ファイルに書いてから名前を変える (途中で失敗しても target は壊れない)。
// Windows は動作中の実行ファイルを上書きできないため、旧版を <target>.old へ退避してから置く
// (退避した旧版は動作中で消せないことが多く、次回の sokki update で消す)。
func replaceBinary(goos, target string, data []byte) error {
	dir := filepath.Dir(target)
	mode := fs.FileMode(0o755)
	if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm() | 0o100 // 元の権限を保つ (所有者の実行権は必ず付ける)
	}
	tmp, err := os.CreateTemp(dir, "."+binaryName+".update-*")
	if err != nil {
		return writeError(dir, err)
	}
	tmpPath := tmp.Name()
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return writeError(dir, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return writeError(dir, err)
	}
	if err := tmp.Close(); err != nil {
		return writeError(dir, err)
	}
	if goos != "windows" {
		if err := os.Chmod(tmpPath, mode); err != nil {
			return writeError(dir, err)
		}
		if err := os.Rename(tmpPath, target); err != nil {
			return writeError(dir, err)
		}
		tmpPath = ""
		return nil
	}

	old := oldPath(target)
	_ = os.Remove(old)
	if err := os.Rename(target, old); err != nil {
		return fmt.Errorf("今の実行ファイルを退避できません (%s): %w", target, err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		if rerr := os.Rename(old, target); rerr != nil {
			return fmt.Errorf("新しい実行ファイルを置けず、元にも戻せませんでした。%s を %s に名前を戻してください: %v (元に戻すときの失敗: %v)", old, target, err, rerr)
		}
		return fmt.Errorf("新しい実行ファイルを置けません (元の版に戻しました): %w", err)
	}
	tmpPath = ""
	removeOld(target)
	return nil
}

// writeError は書き込みの失敗を、権限が原因なら対処が分かる文にする。
func writeError(dir string, err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%s に書き込めません: %w\n対処: このディレクトリに書き込める利用者で実行するか、GitHub Releases から取得して手で置き換えてください", dir, err)
	}
	return fmt.Errorf("実行ファイルを入れ替えられません (%s): %w", dir, err)
}
