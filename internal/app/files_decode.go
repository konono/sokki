package app

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/proc"
)

// mediaDecoder は動画・音声ファイルを ffmpeg で 16 kHz mono の PCM にして読む。
// 録音と違い実時間を待たず (-re を付けず)、ffmpeg が出せる速さで読む。
type mediaDecoder struct {
	cmd    *exec.Cmd
	stdout io.ReadCloser
	reader *bufio.Reader
	stderr *headTailBuffer
	once   sync.Once
}

// pcmSource は PCM を順に返す入力 (テストで差し替える)。
type pcmSource interface {
	// Read は最大 n サンプルを返す。終わりでは io.EOF を返す。
	Read(n int) ([]int16, error)
	// Duration はファイルの長さ (分からなければ 0)。
	Duration() time.Duration
	// Finish は読み終えた後に呼び、ffmpeg が正常終了したかを返す。
	Finish() error
	// Close は途中でやめるときに ffmpeg を止める。
	Close()
}

// startDecode は path の音声の取り出しを始める (映像は無視する)。
func startDecode(ctx context.Context, ffmpegBin, path string) (*mediaDecoder, error) {
	args := []string{
		"-hide_banner", "-nostdin", "-nostats",
		"-i", path,
		"-map", "0:a:0", "-vn", "-sn", "-dn",
		"-ac", "1",
		"-ar", strconv.Itoa(config.SampleRate),
		"-f", "s16le",
		"-",
	}
	cmd := proc.Command(ctx, ffmpegBin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("ffmpeg の stdout を準備できません: %w", err)
	}
	stderr := &headTailBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("ffmpeg を起動できません: %w", err)
	}
	return &mediaDecoder{cmd: cmd, stdout: stdout, reader: bufio.NewReaderSize(stdout, config.SampleRate), stderr: stderr}, nil
}

func (d *mediaDecoder) Read(n int) ([]int16, error) {
	raw := make([]byte, n*2)
	got, err := io.ReadFull(d.reader, raw)
	got -= got % 2
	out := make([]int16, got/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(raw[i*2:]))
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
		if len(out) == 0 {
			err = io.EOF
		}
	}
	return out, err
}

func (d *mediaDecoder) Duration() time.Duration { return parseDuration(d.stderr.String()) }

func (d *mediaDecoder) Finish() error {
	var err error
	d.once.Do(func() {
		_ = d.stdout.Close()
		if werr := d.cmd.Wait(); werr != nil {
			err = decodeError(werr, d.stderr.String())
		}
	})
	return err
}

func (d *mediaDecoder) Close() {
	d.once.Do(func() {
		_ = d.stdout.Close()
		proc.Terminate(d.cmd)
	})
}

var durationRe = regexp.MustCompile(`Duration:\s*(\d+):(\d{2}):(\d{2}(?:\.\d+)?)`)

// parseDuration は ffmpeg -i の出力にある "Duration: HH:MM:SS.xx" を読む。
// 長さが分からない (N/A 等) ときは 0。
func parseDuration(stderr string) time.Duration {
	m := durationRe.FindStringSubmatch(stderr)
	if m == nil {
		return 0
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	s, _ := strconv.ParseFloat(m[3], 64)
	return time.Duration(h)*time.Hour + time.Duration(mi)*time.Minute + time.Duration(s*float64(time.Second))
}

// decodeError は ffmpeg の失敗を、よくある原因が分かる文にする。
func decodeError(werr error, stderr string) error {
	switch {
	case strings.Contains(stderr, "'0:a:0'") || strings.Contains(stderr, "matches no streams"):
		return errors.New("音声が入っていないファイルです")
	case strings.Contains(stderr, "Invalid data found when processing input"):
		return errors.New("動画・音声として読めないファイルです (壊れているか、対応していない形式です)")
	}
	return fmt.Errorf("ffmpeg で読み込めませんでした: %v%s", werr, stderrHint(stderr))
}

// stderrHint は ffmpeg のエラー出力の最後の数行を添える。
func stderrHint(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	tail := strings.TrimSpace(strings.Join(lines, "\n"))
	if tail == "" {
		return ""
	}
	return "\n" + tail
}

// headTailBuffer は先頭 (ファイル情報) と末尾 (エラー) だけを保持する。
// 長いファイルでも ffmpeg の出力でメモリを使い切らないため。
type headTailBuffer struct {
	mu   sync.Mutex
	head []byte
	tail []byte
}

const headTailLimit = 16 << 10

func (b *headTailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if room := headTailLimit - len(b.head); room > 0 {
		if room > len(p) {
			room = len(p)
		}
		b.head = append(b.head, p[:room]...)
		p = p[room:]
	}
	b.tail = append(b.tail, p...)
	if over := len(b.tail) - headTailLimit; over > 0 {
		b.tail = append([]byte(nil), b.tail[over:]...)
	}
	return n, nil
}

func (b *headTailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.head) + string(b.tail)
}
