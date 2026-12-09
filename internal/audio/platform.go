package audio

import (
	"fmt"
	"regexp"
	"runtime"
	"strings"
)

// goos は取り込み方式を選ぶ OS (テストで差し替える)。
var goos = runtime.GOOS

// inputFormat は ffmpeg の入力デバイス方式 (macOS: avfoundation、Windows: dshow)。
func inputFormat() string {
	if goos == "windows" {
		return "dshow"
	}
	return "avfoundation"
}

// listDevicesArgs はデバイス一覧を出させる ffmpeg の引数。
func listDevicesArgs() []string {
	if goos == "windows" {
		return []string{"-hide_banner", "-f", "dshow", "-list_devices", "true", "-i", "dummy"}
	}
	return []string{"-hide_banner", "-f", "avfoundation", "-list_devices", "true", "-i", ""}
}

// captureInput は取り込むデバイスを ffmpeg の -i に渡す形にする。
// avfoundation は番号 (":N")、dshow は名前 ("audio=NAME")。
func captureInput(dev Device) string {
	if goos == "windows" {
		return "audio=" + dev.Name
	}
	return fmt.Sprintf(":%d", dev.Index)
}

// parseDeviceList は ffmpeg -list_devices の出力から音声デバイスを抜き出す。
func parseDeviceList(out string) []Device {
	if goos == "windows" {
		return parseDShowList(out)
	}
	return parseAVFoundationList(out)
}

var (
	// 新しい ffmpeg: [dshow @ 0000...] "Microphone (Realtek Audio)" (audio)
	dshowTaggedRE = regexp.MustCompile(`\]\s+"(.+)"\s+\((audio|video|none)[^)]*\)\s*$`)
	// 古い ffmpeg: 見出し行の後に [dshow @ 0000...]  "Microphone (Realtek Audio)"
	dshowPlainRE = regexp.MustCompile(`\]\s+"(.+)"\s*$`)
)

// parseDShowList は dshow の一覧から音声デバイスを抜き出す
// ("Alternative name" の行は同じデバイスの別名なので読み飛ばす)。
func parseDShowList(out string) []Device {
	var devices []Device
	section := ""
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		switch {
		case strings.Contains(line, "DirectShow audio devices"):
			section = "audio"
			continue
		case strings.Contains(line, "DirectShow video devices"):
			section = "video"
			continue
		case strings.Contains(line, "Alternative name"):
			continue
		}
		var name string
		if m := dshowTaggedRE.FindStringSubmatch(line); m != nil {
			if m[2] != "audio" {
				continue
			}
			name = m[1]
		} else if m := dshowPlainRE.FindStringSubmatch(line); m != nil && section == "audio" {
			name = m[1]
		} else {
			continue
		}
		devices = append(devices, Device{Index: len(devices), Name: name})
	}
	return devices
}

// micPermissionHint はマイクの利用許可の対処。
func micPermissionHint() string {
	if goos == "windows" {
		return "対処: マイクへのアクセスを許可してください\n" +
			"      設定 → プライバシーとセキュリティ → マイク (「デスクトップ アプリがマイクにアクセスできるようにする」をオン)"
	}
	return "対処: 実行元のターミナルアプリに「マイク」アクセス権限を与えてください\n" +
		"      システム設定 → プライバシーとセキュリティ → マイク"
}

// virtualDeviceExamples は会議音声を取り込む仮想デバイスの例。
func virtualDeviceExamples() string {
	if goos == "windows" {
		return "VB-CABLE の CABLE Output / ステレオ ミキサー など"
	}
	return "Loopback / BlackHole 2ch など"
}

// ffmpegInstallHint は ffmpeg が無いときの対処。
func ffmpegInstallHint() string {
	if goos == "windows" {
		return "対処: sokki setup を実行してください (ffmpeg も用意します)"
	}
	return "対処: sokki setup を実行する (ffmpeg も用意します) か、brew install ffmpeg を実行してください"
}
