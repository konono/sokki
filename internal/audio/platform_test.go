package audio

import (
	"reflect"
	"strings"
	"testing"
)

func withGOOS(t *testing.T, os string) {
	t.Helper()
	old := goos
	goos = os
	t.Cleanup(func() { goos = old })
}

// ffmpeg 6 以降の dshow の一覧 (行ごとに種類が付く)。
const dshowTagged = "[dshow @ 000001c2] \"USB Camera\" (video)\r\n" +
	"[dshow @ 000001c2]   Alternative name \"@device_pnp_\\\\?\\usb#vid\"\r\n" +
	"[dshow @ 000001c2] \"マイク (Realtek(R) Audio)\" (audio)\r\n" +
	"[dshow @ 000001c2]   Alternative name \"@device_cm_{33D9A762}\\wave_{1}\"\r\n" +
	"[dshow @ 000001c2] \"CABLE Output (VB-Audio Virtual Cable)\" (audio)\r\n" +
	"[dshow @ 000001c2]   Alternative name \"@device_cm_{33D9A762}\\wave_{2}\"\r\n" +
	"[dshow @ 000001c2] \"OBS Virtual Camera\" (none)\r\n" +
	"dummy: Immediate exit requested\r\n"

// 古い ffmpeg の dshow の一覧 (見出しで種類を分ける)。
const dshowSections = "[dshow @ 0000] DirectShow video devices (some may be both video and audio devices)\n" +
	"[dshow @ 0000]  \"USB Camera\"\n" +
	"[dshow @ 0000]     Alternative name \"@device_pnp_x\"\n" +
	"[dshow @ 0000] DirectShow audio devices\n" +
	"[dshow @ 0000]  \"Stereo Mix (Realtek High Definition Audio)\"\n" +
	"[dshow @ 0000]     Alternative name \"@device_cm_y\"\n"

func TestParseDShowList(t *testing.T) {
	withGOOS(t, "windows")
	cases := map[string][]Device{
		dshowTagged: {
			{Index: 0, Name: "マイク (Realtek(R) Audio)"},
			{Index: 1, Name: "CABLE Output (VB-Audio Virtual Cable)"},
		},
		dshowSections: {{Index: 0, Name: "Stereo Mix (Realtek High Definition Audio)"}},
	}
	for in, want := range cases {
		if got := parseDeviceList(in); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	}
}

func TestWindowsCaptureArgs(t *testing.T) {
	withGOOS(t, "windows")
	dev := Device{Index: 1, Name: "CABLE Output (VB-Audio Virtual Cable)"}
	if got := captureInput(dev); got != "audio=CABLE Output (VB-Audio Virtual Cable)" {
		t.Errorf("captureInput = %q", got)
	}
	if inputFormat() != "dshow" || !strings.Contains(strings.Join(listDevicesArgs(), " "), "-f dshow -list_devices true") {
		t.Errorf("format %q args %v", inputFormat(), listDevicesArgs())
	}
	// 既定名 (部分一致) で VB-CABLE を選べる。
	got, err := MatchDevice(parseDeviceList(dshowTagged), "CABLE Output")
	if err != nil || got.Name != dev.Name {
		t.Errorf("MatchDevice = %+v, %v", got, err)
	}
	if d, _ := SuggestDevice(parseDeviceList(dshowTagged)); d.Name != dev.Name {
		t.Errorf("SuggestDevice = %+v", d)
	}
	if q := quoteShell("Bob's CABLE"); q != `'Bob''s CABLE'` {
		t.Errorf("quoteShell = %s", q)
	}
	if !strings.Contains(micPermissionHint(), "設定 → プライバシーとセキュリティ → マイク") {
		t.Error(micPermissionHint())
	}
}

func TestMacCaptureArgs(t *testing.T) {
	withGOOS(t, "darwin")
	if got := captureInput(Device{Index: 2, Name: "Conference Output"}); got != ":2" {
		t.Errorf("captureInput = %q", got)
	}
	if inputFormat() != "avfoundation" {
		t.Error(inputFormat())
	}
}
