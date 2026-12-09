package vad

import (
	"fmt"
	"math"
	"testing"
	"time"
)

const (
	sr = 16000
	fs = 320
)

func testOptions() Options {
	return Options{
		SampleRate:      sr,
		FrameSamples:    fs,
		SilenceHangover: 700 * time.Millisecond,
		MinSpeech:       400 * time.Millisecond,
		MaxSegment:      25 * time.Second,
		Preroll:         300 * time.Millisecond,
		FloorRatio:      3.0,
		AbsThreshold:    0.006,
		ShowInterim:     true,
		InterimAfter:    2500 * time.Millisecond,
		InterimInterval: 2000 * time.Millisecond,
	}
}

// tone は発話に相当する振幅のフレームを作る。
func tone(amp float64) []int16 {
	f := make([]int16, fs)
	for i := range f {
		f[i] = int16(amp * 32767 * math.Sin(float64(i)*0.3))
	}
	return f
}

// silence はほぼ無音のフレームを作る。
func silence() []int16 {
	return tone(0.0005)
}

// feed は同じフレームを n 回流し、発生したイベントを集める。
func feed(s *Segmenter, frame []int16, n int) []Event {
	var evs []Event
	for i := 0; i < n; i++ {
		evs = append(evs, s.Push(append([]int16(nil), frame...))...)
	}
	return evs
}

func finals(evs []Event) []Event {
	var out []Event
	for _, e := range evs {
		if e.Kind == Final {
			out = append(out, e)
		}
	}
	return out
}

func TestSilenceProducesNoSegment(t *testing.T) {
	s := New(testOptions())
	evs := feed(s, silence(), 250) // 5 秒
	if got := len(finals(evs)); got != 0 {
		t.Fatalf("無音から確定区間が出た: %d 件", got)
	}
}

func TestSpeechThenSilenceEmitsOneFinal(t *testing.T) {
	s := New(testOptions())
	var evs []Event
	evs = append(evs, feed(s, silence(), 50)...)  // 1 秒の無音でフロア学習
	evs = append(evs, feed(s, tone(0.2), 100)...) // 2 秒の発話
	evs = append(evs, feed(s, silence(), 60)...)  // 1.2 秒の無音 → 確定

	f := finals(evs)
	if len(f) != 1 {
		t.Fatalf("確定区間は 1 件のはずが %d 件", len(f))
	}
	// 2 秒の発話 + preroll 0.3 秒程度。
	dur := f[0].End - f[0].Start
	if dur < 1900*time.Millisecond || dur > 3600*time.Millisecond {
		t.Fatalf("区間長が想定外: %v", dur)
	}
	if f[0].Start < 500*time.Millisecond {
		t.Fatalf("開始時刻が早すぎる: %v", f[0].Start)
	}
	if len(f[0].Audio) == 0 {
		t.Fatal("音声が空")
	}
}

func TestShortBlipIsDiscarded(t *testing.T) {
	s := New(testOptions())
	feed(s, silence(), 50)
	evs := feed(s, tone(0.2), 8) // 160ms < MinSpeech
	evs = append(evs, feed(s, silence(), 60)...)

	// 発話実時間 160ms は MinSpeech(400ms) 未満なので破棄される
	// (preroll や後続無音は発話長に数えない)。
	if got := len(finals(evs)); got != 0 {
		t.Fatalf("短い雑音が確定区間になった: %d 件", got)
	}
}

func TestInterimEmittedDuringLongSpeech(t *testing.T) {
	s := New(testOptions())
	feed(s, silence(), 50)
	evs := feed(s, tone(0.2), 300) // 6 秒の連続発話

	var interim int
	for _, e := range evs {
		if e.Kind == Interim {
			interim++
		}
	}
	if interim < 2 {
		t.Fatalf("長い発話中の暫定結果が足りない: %d 件", interim)
	}
}

func TestMaxSegmentForcesCut(t *testing.T) {
	opt := testOptions()
	opt.MaxSegment = 2 * time.Second
	opt.ShowInterim = false
	s := New(opt)
	feed(s, silence(), 50)
	evs := feed(s, tone(0.2), 500) // 10 秒の連続発話

	f := finals(evs)
	if len(f) < 4 {
		t.Fatalf("最大長での強制分割が効いていない: %d 件", len(f))
	}
	for _, e := range f {
		if e.End-e.Start > 2500*time.Millisecond {
			t.Fatalf("区間が最大長を超えた: %v", e.End-e.Start)
		}
	}
}

func TestFlushEmitsPendingSpeech(t *testing.T) {
	s := New(testOptions())
	feed(s, silence(), 50)
	feed(s, tone(0.2), 100) // 発話中のまま終了

	ev, ok := s.Flush()
	if !ok {
		t.Fatal("終了時に残った発話が確定しなかった")
	}
	if ev.Kind != Final {
		t.Fatalf("Flush は Final を返すべき: %v", ev.Kind)
	}
	if _, ok := s.Flush(); ok {
		t.Fatal("2 回目の Flush で区間が出た")
	}
}

func TestNoiseFloorAdaptsToSteadyBackground(t *testing.T) {
	s := New(testOptions())
	// そこそこ大きい定常雑音を流してもフロアが追従し、確定区間を出さない。
	evs := feed(s, tone(0.01), 400)
	if got := len(finals(evs)); got > 1 {
		t.Fatalf("定常雑音で確定区間が連発した: %d 件", got)
	}
}

// 大きい声の後に、下限しきい値は超えるが声より 20 dB 以上小さい背景雑音が続く場合。
// ReleaseRatio があれば背景雑音で区間が終わり、無ければ最大長まで続く。
func TestReleaseRatioEndsSegmentOnBackgroundNoise(t *testing.T) {
	run := func(ratio float64) []Event {
		opt := testOptions()
		opt.AbsThreshold = 0.0002
		opt.ShowInterim = false
		opt.MaxSegment = 10 * time.Second
		opt.ReleaseRatio = ratio
		s := New(opt)
		var evs []Event
		evs = append(evs, feed(s, silence(), 50)...)    // 雑音床は約 0.00035
		evs = append(evs, feed(s, tone(0.2), 100)...)   // 2 秒の大きい声 (RMS 約 0.14)
		evs = append(evs, feed(s, tone(0.005), 150)...) // 3 秒の背景雑音 (RMS 約 0.0035)
		return finals(evs)
	}
	if got := run(0); len(got) != 0 {
		t.Fatalf("ReleaseRatio 無しでは背景雑音を発話とみなし区間が終わらないはず: %d 件", len(got))
	}
	got := run(0.1)
	if len(got) != 1 {
		t.Fatalf("ReleaseRatio 0.1 では背景雑音で区間が終わるはず: %d 件", len(got))
	}
	if d := got[0].End - got[0].Start; d > 3500*time.Millisecond {
		t.Fatalf("区間に背景雑音が含まれすぎている: %v", d)
	}
}

// 小さい声だけの区間では、声の大きさ基準が下限しきい値より下になり判定は変わらない。
func TestReleaseRatioKeepsQuietSpeech(t *testing.T) {
	opt := testOptions()
	opt.AbsThreshold = 0.0002
	opt.ReleaseRatio = 0.1
	opt.ShowInterim = false
	s := New(opt)
	quiet := func() []int16 { return tone(0.002) } // RMS 約 0.0014 (FLEURS の小さい発話相当)
	var evs []Event
	evs = append(evs, feed(s, tone(0.0001), 50)...)
	evs = append(evs, feed(s, quiet(), 100)...)
	evs = append(evs, feed(s, tone(0.0001), 60)...)
	f := finals(evs)
	if len(f) != 1 {
		t.Fatalf("小さい声が 1 区間として確定するはず: %d 件", len(f))
	}
	if d := f[0].End - f[0].Start; d < 1900*time.Millisecond {
		t.Fatalf("小さい声の区間が短すぎる: %v", d)
	}
}

// 既定値 (0.004) のままでは小さい声を捨ててしまうことの確認 (改善の前提)。
func TestDefaultThresholdDropsQuietSpeech(t *testing.T) {
	opt := testOptions()
	opt.AbsThreshold = 0.004
	s := New(opt)
	var evs []Event
	evs = append(evs, feed(s, tone(0.0001), 50)...)
	evs = append(evs, feed(s, tone(0.002), 100)...)
	evs = append(evs, feed(s, tone(0.0001), 60)...)
	if got := len(finals(evs)); got != 0 {
		t.Fatalf("0.004 では小さい声は検出されない想定: %d 件", got)
	}
}

// whiteNoise は周期性のない雑音フレームを作る (息・空調の代わり)。
func whiteNoise(amp float64, seed uint32) []int16 {
	f := make([]int16, fs)
	x := seed
	for i := range f {
		x = x*1664525 + 1013904223
		f[i] = int16(amp * 32767 * (float64(x>>8)/float64(1<<24)*2 - 1))
	}
	return f
}

func TestVoicingSeparatesToneFromNoise(t *testing.T) {
	win := append(tone(0.1), tone(0.1)...)
	if v := voicing(win); v < voicedThreshold {
		t.Fatalf("周期的な音が有声と判定されない: %v", v)
	}
	noise := append(whiteNoise(0.1, 1), whiteNoise(0.1, 2)...)
	if v := voicing(noise); v >= voicedThreshold {
		t.Fatalf("雑音が有声と判定された: %v", v)
	}
}

// MinVoiced があれば、しきい値を超える雑音だけの区間は捨て、有声の区間は残す。
func TestMinVoicedDiscardsNoiseOnlySegment(t *testing.T) {
	run := func(minVoiced time.Duration, speech func(int) []int16) int {
		opt := testOptions()
		opt.AbsThreshold = 0.0002
		opt.ShowInterim = false
		opt.MinVoiced = minVoiced
		s := New(opt)
		var evs []Event
		evs = append(evs, feed(s, tone(0.0001), 50)...)
		for i := 0; i < 50; i++ { // 1 秒
			evs = append(evs, s.Push(speech(i))...)
		}
		evs = append(evs, feed(s, tone(0.0001), 60)...)
		return len(finals(evs))
	}
	noise := func(i int) []int16 { return whiteNoise(0.01, uint32(i+1)) }
	voiced := func(int) []int16 { return tone(0.01) }
	if got := run(0, noise); got != 1 {
		t.Fatalf("MinVoiced 無しでは雑音も区間になる想定: %d", got)
	}
	if got := run(100*time.Millisecond, noise); got != 0 {
		t.Fatalf("雑音だけの区間は捨てるはず: %d", got)
	}
	if got := run(100*time.Millisecond, voiced); got != 1 {
		t.Fatalf("有声の区間は残すはず: %d", got)
	}
}

func BenchmarkPushWithVoicing(b *testing.B) {
	opt := testOptions()
	opt.AbsThreshold = 0.0002
	opt.ReleaseRatio = 0.1
	opt.MinVoiced = 100 * time.Millisecond
	opt.ShowInterim = false
	s := New(opt)
	frame := tone(0.1)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Push(frame)
	}
}

// 起動時から雑音床×FloorRatio を超える定常雑音がある場合。有声音の判定が無いと
// 雑音を発話とみなし続けて区間が最大長まで続く。有声音の判定があれば、母音を
// 含まない区間を雑音として捨て、その音量を雑音床として学ぶので追従できる。
func TestUnvoicedSegmentTeachesNoiseFloor(t *testing.T) {
	run := func(minVoiced time.Duration) (finalsDuringNoise int, speechFound bool) {
		opt := testOptions()
		opt.AbsThreshold = 0.0002
		opt.ShowInterim = false
		opt.MinVoiced = minVoiced
		s := New(opt)
		noise := func(i int) []int16 { return whiteNoise(0.01, uint32(i+1)) } // RMS 約 0.0058
		var evs []Event
		for i := 0; i < 500; i++ { // 10 秒の雑音
			evs = append(evs, s.Push(noise(i))...)
		}
		finalsDuringNoise = len(finals(evs))
		evs = nil
		for i := 0; i < 100; i++ { // 雑音に重なった 2 秒の発話
			f := noise(1000 + i)
			for j, v := range tone(0.2) {
				f[j] = int16(max(-32768, min(32767, int(f[j])+int(v))))
			}
			evs = append(evs, s.Push(f)...)
		}
		for i := 0; i < 60; i++ {
			evs = append(evs, s.Push(noise(2000+i))...)
		}
		return finalsDuringNoise, len(finals(evs)) == 1
	}
	if _, found := run(0); found {
		t.Fatal("有声音の判定が無いと雑音を発話とみなし続け、発話の区切りが取れない想定")
	}
	n, found := run(100 * time.Millisecond)
	if n != 0 {
		t.Fatalf("雑音だけの間に確定区間が出た: %d", n)
	}
	if !found {
		t.Fatal("雑音床が追従し、発話を 1 区間として切り出せるはず")
	}
}

// 下限しきい値を下げても、雑音床を高めの初期値から始めれば、起動直後から
// 雑音床×FloorRatio を超える雑音があっても文の間で区切れる。
func TestInitialFloorAvoidsStuckOnStartupNoise(t *testing.T) {
	run := func(initial float64) []Event {
		opt := testOptions()
		opt.AbsThreshold = 0.0002
		opt.InitialFloor = initial
		opt.ShowInterim = false
		opt.MinVoiced = 100 * time.Millisecond
		s := New(opt)
		var evs []Event
		n := 0
		push := func(speech bool, frames int) {
			for i := 0; i < frames; i++ {
				f := whiteNoise(0.01, uint32(n+1)) // RMS 約 0.0058 の背景雑音
				n++
				if speech {
					for j, v := range tone(0.2) {
						f[j] = int16(max(-32768, min(32767, int(f[j])+int(v))))
					}
				}
				evs = append(evs, s.Push(f)...)
			}
		}
		push(false, 10) // 0.2 秒後に話し始める
		for range 4 {
			push(true, 75)  // 1.5 秒の発話
			push(false, 50) // 1 秒の間
		}
		return finals(evs)
	}
	if got := run(0); len(got) >= 4 {
		t.Fatalf("初期値が低いと雑音を発話とみなし続け、文ごとに区切れない想定: %d 件", len(got))
	}
	if got := run(0.004); len(got) != 4 {
		t.Fatalf("初期値を高めにすれば文ごとに 4 区間になるはず: %d 件", len(got))
	}
}

// 静かな入力では、高めの初期値から数秒で雑音床が下がり、小さい声を拾える。
func TestInitialFloorDecaysForQuietSpeech(t *testing.T) {
	opt := testOptions()
	opt.AbsThreshold = 0.0002
	opt.InitialFloor = 0.004
	opt.ShowInterim = false
	opt.MinVoiced = 100 * time.Millisecond
	s := New(opt)
	var evs []Event
	evs = append(evs, feed(s, tone(0.0001), 150)...) // 3 秒の静かな入力
	evs = append(evs, feed(s, tone(0.002), 100)...)  // RMS 約 0.0014 の小さい声
	evs = append(evs, feed(s, tone(0.0001), 60)...)
	if got := len(finals(evs)); got != 1 {
		t.Fatalf("3 秒後の小さい声を拾えるはず: %d 件", got)
	}
}

// 起動直後 (雑音床が高めの初期値のまま) でも、周期を持つ小さい声は VoicedOnset で拾える。
func TestVoicedOnsetCatchesQuietSpeechAtStartup(t *testing.T) {
	run := func(onset bool) int {
		opt := testOptions()
		opt.AbsThreshold = 0.0002
		opt.InitialFloor = 0.004
		opt.ShowInterim = false
		opt.MinVoiced = 100 * time.Millisecond
		opt.VoicedOnset = onset
		s := New(opt)
		var evs []Event
		evs = append(evs, feed(s, tone(0.0001), 10)...) // 0.2 秒後に話し始める
		for i := range 100 {                            // RMS 約 0.0014 以下の小さい声
			evs = append(evs, s.Push(syllable(0.002, i))...)
		}
		evs = append(evs, feed(s, tone(0.0001), 60)...)
		return len(finals(evs))
	}
	if got := run(false); got != 0 {
		t.Fatalf("VoicedOnset 無しでは雑音床が下がる前の小さい声は拾えない想定: %d", got)
	}
	if got := run(true); got != 1 {
		t.Fatalf("VoicedOnset があれば起動直後の小さい声を拾えるはず: %d", got)
	}
}

// VoicedOnset でも、周期を持たない雑音は発話にしない。
func TestVoicedOnsetIgnoresNoise(t *testing.T) {
	opt := testOptions()
	opt.AbsThreshold = 0.0002
	opt.InitialFloor = 0.004
	opt.ShowInterim = false
	opt.MinVoiced = 100 * time.Millisecond
	opt.VoicedOnset = true
	s := New(opt)
	var evs []Event
	for i := 0; i < 500; i++ { // 10 秒の雑音 (雑音床の初期値より小さい)
		evs = append(evs, s.Push(whiteNoise(0.003, uint32(i+1)))...)
	}
	if got := len(finals(evs)); got != 0 {
		t.Fatalf("雑音だけで確定区間が出た: %d", got)
	}
}

// hum は電源ハム (50 Hz とその倍音) のフレームを作る。周期を持つが話し声ではない。
func hum(amp float64, frame int) []int16 {
	f := make([]int16, 320)
	for i := range f {
		t := float64(frame*320+i) / 16000
		var v float64
		for k := 1; k <= 8; k++ {
			v += math.Pow(0.6, float64(k-1)) * math.Sin(2*math.Pi*50*float64(k)*t+float64(k))
		}
		f[i] = int16(amp * 32767 * v / 2.5)
	}
	return f
}

func quietVoicedOptions() Options {
	opt := testOptions()
	opt.AbsThreshold = 0.0002
	opt.InitialFloor = 0.004
	opt.ShowInterim = false
	opt.MinVoiced = 100 * time.Millisecond
	opt.ReleaseRatio = 0.1
	opt.VoicedOnset = true
	return opt
}

// 電源ハムは周期を持つが、起動直後からずっと鳴っていても発話にしない。
func TestVoicedOnsetIgnoresHumFromStartup(t *testing.T) {
	s := New(quietVoicedOptions())
	var evs []Event
	for i := 0; i < 1500; i++ { // 30 秒
		evs = append(evs, s.Push(hum(0.002, i))...)
	}
	if ev, ok := s.Flush(); ok {
		evs = append(evs, ev)
	}
	if got := len(finals(evs)); got != 0 {
		t.Fatalf("ハムだけで確定区間が出た: %d", got)
	}
}

// 静かな状態から途中でハムが鳴り始めても (雑音床の FloorRatio 倍を超えても) 発話にせず、
// その後の小さい声は拾える。
func TestHumStartingMidSessionIsLearned(t *testing.T) {
	s := New(quietVoicedOptions())
	var evs []Event
	n := 0
	push := func(f func(int) []int16, frames int) {
		for i := 0; i < frames; i++ {
			evs = append(evs, s.Push(f(n))...)
			n++
		}
	}
	quiet := func(int) []int16 { return tone(0.0001) }
	h := func(i int) []int16 { return hum(0.003, i) }
	push(quiet, 150)
	push(h, 500) // 10 秒のハム
	if got := len(finals(evs)); got != 0 {
		t.Fatalf("ハムで確定区間が出た: %d", got)
	}
	// ハムの上に声を重ねる (声だけでハムの約 4 倍の音量)。
	push(func(i int) []int16 {
		f := h(i)
		for j, v := range syllable(0.02, i) {
			f[j] += v
		}
		return f
	}, 100)
	push(h, 60)
	if got := len(finals(evs)); got != 1 {
		t.Fatalf("ハムの上の声は 1 区間として拾えるはず: %d", got)
	}
}

// syllable は音節ごとに音量が上下する (4 Hz) 周期音で、話し声の代わりに使う。
func syllable(amp float64, frame int) []int16 {
	g := 0.5 + 0.5*math.Abs(math.Sin(2*math.Pi*4*float64(frame)*0.02))
	return tone(amp * g)
}

// 定常音の判定 (unvoicedAbort) より短いまま録音が終わっても、定常音だけの区間は確定しない。
func TestFlushDiscardsShortHum(t *testing.T) {
	s := New(quietVoicedOptions())
	var evs []Event
	for i := 0; i < 60; i++ { // 1.2 秒
		evs = append(evs, s.Push(hum(0.002, i))...)
	}
	if ev, ok := s.Flush(); ok {
		evs = append(evs, ev)
	}
	if got := len(finals(evs)); got != 0 {
		t.Fatalf("短いハムが確定した: %d", got)
	}
	// 同じ長さでも音量が上下する声なら確定する。
	s = New(quietVoicedOptions())
	evs = nil
	for i := 0; i < 60; i++ {
		evs = append(evs, s.Push(syllable(0.02, i))...)
	}
	if ev, ok := s.Flush(); ok {
		evs = append(evs, ev)
	}
	if got := len(finals(evs)); got != 1 {
		t.Fatalf("短い声は確定するはず: %d", got)
	}
}

// 発話中の打鍵音 (大きく周期を持たない音) で区間の声の大きさの基準が上がらず、
// 続く小さめの語を無音とみなして区間を切らない。
func TestKeyClicksDoNotRaiseSpeechLevel(t *testing.T) {
	s := New(quietVoicedOptions())
	var evs []Event
	n := 0
	push := func(f func(int) []int16, frames int) {
		for i := 0; i < frames; i++ {
			evs = append(evs, s.Push(f(n))...)
			n++
		}
	}
	quiet := func(int) []int16 { return tone(0.0001) }
	push(quiet, 75)
	push(func(i int) []int16 { return syllable(0.02, i) }, 50)
	push(func(i int) []int16 { return whiteNoise(0.6, uint32(i+1)) }, 10) // 0.2 秒の打鍵音
	push(func(i int) []int16 { return syllable(0.006, i) }, 75)           // 少し小さくなった声
	push(quiet, 60)
	if got := len(finals(evs)); got != 1 {
		t.Fatalf("打鍵音の後の小さめの声で区間が切れた: %d 区間", got)
	}
}

// voice は f0 Hz の声の代わりの音 (基本周波数と倍音、連続した位相)。gain は各フレームの音量、
// drift は声の高さの揺れ (比、5 Hz で上下)。
func voice(amp, f0, drift float64, frames int, gain func(int) float64) [][]int16 {
	out := make([][]int16, frames)
	var phase float64
	for fi := range out {
		f := make([]int16, 320)
		for i := range f {
			t := float64(fi*320+i) / 16000
			phase += 2 * math.Pi * f0 * (1 + drift*math.Sin(2*math.Pi*5*t)) / 16000
			v := math.Sin(phase) + 0.5*math.Sin(2*phase) + 0.25*math.Sin(3*phase)
			f[i] = int16(amp * gain(fi) * 32767 * v / 1.75)
		}
		out[fi] = f
	}
	return out
}

func voicedDuration(evs []Event) time.Duration {
	var d time.Duration
	for _, e := range finals(evs) {
		d += e.End - e.Start
	}
	return d
}

// 起動直後から小さい声で話し続けても、雑音床が初期値のままなので途中で消えない (rev 指摘の再現)。
func TestQuietSpeechFromStartupIsNotCutAfterOneSecond(t *testing.T) {
	s := New(quietVoicedOptions())
	var evs []Event
	syll := func(fi int) float64 { return 0.5 + 0.5*math.Abs(math.Sin(2*math.Pi*4*float64(fi)*0.02)) }
	for _, f := range voice(0.002, 180, 0.03, 150, syll) { // 3 秒
		evs = append(evs, s.Push(f)...)
	}
	for i := 0; i < 60; i++ {
		evs = append(evs, s.Push(tone(0.0001))...)
	}
	if got := voicedDuration(evs); got < 2800*time.Millisecond {
		t.Fatalf("3 秒の小さい声のうち %v しか確定しなかった", got)
	}
}

// 「えーー」のように音量の起伏が小さい持続母音は、声の高さが揺らぐので定常音として捨てない。
func TestSustainedVowelIsNotStationary(t *testing.T) {
	s := New(quietVoicedOptions())
	var evs []Event
	for i := 0; i < 75; i++ {
		evs = append(evs, s.Push(tone(0.0001))...)
	}
	for _, f := range voice(0.02, 120, 0.03, 100, func(int) float64 { return 1 }) { // 2 秒
		evs = append(evs, s.Push(f)...)
	}
	for i := 0; i < 60; i++ {
		evs = append(evs, s.Push(tone(0.0001))...)
	}
	if got := len(finals(evs)); got != 1 {
		t.Fatalf("持続母音が確定しなかった: %d", got)
	}
}

// MaxSegment に達したら、手前 SplitSearch の幅で最も静かな位置 (語の切れ目) で区切り、
// 後ろの音声は次の区間の先頭に持ち越す。
func TestSplitAtQuietestPoint(t *testing.T) {
	run := func(search time.Duration) []Event {
		opt := quietVoicedOptions()
		opt.MaxSegment = 12 * time.Second
		opt.SplitSearch = search
		s := New(opt)
		var evs []Event
		for i := 0; i < 75; i++ {
			evs = append(evs, s.Push(tone(0.0001))...)
		}
		// 10 秒話し、0.2 秒の短い間 (確定しない長さ) をはさんで 6 秒話す。
		n := 0
		for i := 0; i < 500; i++ {
			evs = append(evs, s.Push(syllable(0.02, n))...)
			n++
		}
		for i := 0; i < 10; i++ {
			evs = append(evs, s.Push(tone(0.0001))...)
		}
		for i := 0; i < 300; i++ {
			evs = append(evs, s.Push(syllable(0.02, n))...)
			n++
		}
		for i := 0; i < 60; i++ {
			evs = append(evs, s.Push(tone(0.0001))...)
		}
		return finals(evs)
	}
	speechStart := 1500 * time.Millisecond
	gap := speechStart + 10*time.Second // 間の始まり
	exact := run(0)
	if len(exact) != 2 || exact[0].End-exact[0].Start != 12*time.Second {
		t.Fatalf("SplitSearch なしは 12 秒ちょうどで切るはず: %v", spans(exact))
	}
	got := run(3 * time.Second)
	if len(got) != 2 {
		t.Fatalf("2 区間になるはず: %v", spans(got))
	}
	if got[0].End < gap || got[0].End > gap+200*time.Millisecond {
		t.Fatalf("間 (%v〜%v) で区切るはず: %v", gap, gap+200*time.Millisecond, spans(got))
	}
	if got[1].Start != got[0].End {
		t.Fatalf("後ろの区間は区切った位置から続くはず: %v", spans(got))
	}
	// 区切った後ろの発話 (約 6 秒) が丸ごと後ろの区間に入る。
	if got[1].End-got[1].Start < 6*time.Second {
		t.Fatalf("後ろの区間が短い: %v", spans(got))
	}
}

func spans(evs []Event) []string {
	var out []string
	for _, e := range evs {
		out = append(out, fmt.Sprintf("%v-%v", e.Start, e.End))
	}
	return out
}

// 探す幅が最大長以上でも、区間の前半では切らない (頭だけが短く残って捨てられないため)。
func TestSplitSearchNeverCutsFirstHalf(t *testing.T) {
	opt := quietVoicedOptions()
	opt.MaxSegment = 12 * time.Second
	opt.SplitSearch = 30 * time.Second
	s := New(opt)
	var evs []Event
	for i := 0; i < 75; i++ {
		evs = append(evs, s.Push(tone(0.0001))...)
	}
	// 2 秒話し、0.2 秒の間をはさんで 14 秒話す。最も静かなのは前半にある間。
	n := 0
	for i := 0; i < 100; i++ {
		evs = append(evs, s.Push(syllable(0.02, n))...)
		n++
	}
	for i := 0; i < 10; i++ {
		evs = append(evs, s.Push(tone(0.0001))...)
	}
	for i := 0; i < 700; i++ {
		evs = append(evs, s.Push(syllable(0.02, n))...)
		n++
	}
	for i := 0; i < 60; i++ {
		evs = append(evs, s.Push(tone(0.0001))...)
	}
	got := finals(evs)
	if len(got) != 2 {
		t.Fatalf("2 区間になるはず: %v", spans(got))
	}
	if d := got[0].End - got[0].Start; d < 6*time.Second {
		t.Fatalf("前半で切っている (%v): %v", d, spans(got))
	}
	if got[1].Start != got[0].End {
		t.Fatalf("後ろの区間は区切った位置から続くはず: %v", spans(got))
	}
}

// 最大長の直前で区切り、続きが短いまま発話が終わっても、続きを捨てない
// (MinSpeech・MinVoiced に届かなくても、前の区間と合わせて 1 つの発話)。
func TestShortCarriedTailIsKept(t *testing.T) {
	opt := quietVoicedOptions()
	opt.MinSpeech = 400 * time.Millisecond
	opt.MaxSegment = 2 * time.Second
	opt.SplitSearch = 500 * time.Millisecond
	s := New(opt)
	var evs []Event
	for i := 0; i < 75; i++ {
		evs = append(evs, s.Push(tone(0.0001))...)
	}
	// 1.4 秒話し、0.1 秒の間をはさんで 0.3 秒話して終わる。区間 (preroll 込み) が
	// 2 秒に達するのは後ろの発話の途中で、最も静かな間で区切ると続きは 0.3 秒しかない。
	n := 0
	for i := 0; i < 70; i++ {
		evs = append(evs, s.Push(syllable(0.02, n))...)
		n++
	}
	for i := 0; i < 5; i++ {
		evs = append(evs, s.Push(tone(0.0001))...)
	}
	for i := 0; i < 15; i++ {
		evs = append(evs, s.Push(syllable(0.02, n))...)
		n++
	}
	speechEnd := 1500*time.Millisecond + 1800*time.Millisecond
	for i := 0; i < 60; i++ {
		evs = append(evs, s.Push(tone(0.0001))...)
	}
	got := finals(evs)
	if len(got) != 2 {
		t.Fatalf("区切った前後の 2 区間になるはず: %v", spans(got))
	}
	if got[1].Start != got[0].End || got[1].End < speechEnd {
		t.Fatalf("発話の末尾 (%v) まで含むはず: %v", speechEnd, spans(got))
	}
}
