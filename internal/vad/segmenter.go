// Package vad は音声区間検出と発話単位への切り出しを行う。
//
// 外部依存を持たない純粋なロジックとして実装してあり、
// 実機の音声デバイスなしに単体テストできる。
package vad

import (
	"math"
	"sort"
	"time"
)

// Kind はセグメンタが出すイベント種別。
type Kind int

const (
	// Interim は発話継続中の暫定結果用スナップショット。ファイルには書かない。
	Interim Kind = iota
	// Final は無音境界 (または最大長) で確定した発話区間。
	Final
)

// Event は検出された音声区間。
type Event struct {
	Kind  Kind
	Audio []int16       // 16 kHz モノラル PCM
	Start time.Duration // 会議開始からの開始時刻
	End   time.Duration // 会議開始からの終了時刻
}

// Discard records a segment rejected by MinSpeech, including its input range.
type Discard struct {
	Start, End    time.Duration
	Samples       int
	SpeechSamples int64
}

// Options は検出パラメータ。
type Options struct {
	SampleRate      int
	FrameSamples    int
	SilenceHangover time.Duration // この長さの無音で発話終了とみなす
	MinSpeech       time.Duration // これより短い区間は捨てる
	MaxSegment      time.Duration // 無音が来なくてもここで強制的に切る
	// SplitSearch は MaxSegment で区切るとき、手前のこの幅から音の最も小さい位置を探して
	// 区切る (0 なら MaxSegment ちょうどで切る)。ちょうどで切ると語の途中で切れ、
	// その語が前後の区間に分かれて誤認識されやすい。区切った後ろの音声は次の区間に持ち越す。
	SplitSearch  time.Duration
	Preroll      time.Duration // 発話開始前にさかのぼって残す長さ
	FloorRatio   float64       // 雑音フロアの何倍を発話とみなすか
	AbsThreshold float64       // 雑音フロアによらない下限しきい値
	// ReleaseRatio は発話中に「無音」とみなす音量を、その区間の話し声の大きさに
	// 対する比で決める (0 で無効)。0.1 なら話し声より 20 dB 小さい音を無音とする。
	// 下限しきい値を下げて小さい声を拾えるようにすると、大きい声の話者では
	// 文の間の背景雑音まで発話と判定され、区間が最大長まで切れなくなる。
	// 区間ごとの声の大きさを基準にすると、大きい声では背景雑音で区切れ、
	// 小さい声では基準が下限しきい値より下になり判定は変わらない。
	ReleaseRatio float64
	// MinVoiced は確定に必要な有声音 (周期性のある音) の長さ (0 で無効)。
	// 下限しきい値を下げると、息・空調・物音だけの区間も切り出される。
	// whisper はそうした区間で「ありがとうございました」等を作り出すため、
	// 母音を含まない区間は認識に回さず捨てる。小さい声でも母音は周期を持つ。
	MinVoiced time.Duration
	// InitialFloor は雑音床の初期値 (0 なら AbsThreshold)。AbsThreshold を小さい声に
	// 合わせて下げても、起動直後は高めの雑音床から始めて雑音を発話とみなさない。
	// 指定した場合、無音中に雑音床が下がる速さを上げる (約 1 秒、はっきり静かなら
	// 約 0.2 秒の時定数) ので、静かな入力では 1 秒以内に小さい声を拾えるようになる。
	InitialFloor float64
	// VoicedOnset は、周期を持つ音 (母音など) を雑音床の FloorRatio 倍に届かなくても
	// 発話とみなす (MinVoiced が必要)。雑音とほぼ同じ音量の小さい声や、雑音床が
	// 下がりきる前の起動直後の小さい声を拾うため。
	VoicedOnset     bool
	ShowInterim     bool
	InterimAfter    time.Duration // 発話開始からこの時間で最初の暫定結果
	InterimInterval time.Duration // 以後の暫定結果の間隔
}

// Segmenter は PCM を順に受け取り、発話区間を切り出す。
type Segmenter struct {
	opt Options

	// 発話開始を判定するのに必要な連続フレーム数 (100ms)。
	onsetFrames int

	preroll     []int16 // 直近の無音を保持するリングバッファ相当
	prerollMax  int
	current     []int16
	inSpeech    bool
	onsetCount  int
	silentCount int

	noiseFloor   float64
	totalSamp    int64   // 取り込み済み総サンプル数 (時刻計算用)
	segStart     int64   // 現在の区間の開始サンプル位置
	nextInterm   int64   // 次に暫定結果を出すサンプル位置
	speechSamp   int64   // 現在の区間のうち発話と判定されたサンプル数
	keepTailSamp int64   // 確定時に末尾へ残す無音の長さ
	speechLevel  float64 // 現在の区間の話し声の大きさ (発話フレームの RMS の移動平均)
	voicedSamp   int64   // 現在の区間のうち有声と判定されたサンプル数
	prevFrame    []int16 // 有声判定で直前のフレームとつなげて使う

	segLevels []float64 // 有声音を含まない区間を雑音として学習するため、区間内のフレーム音量を保持する
	// floorLearned は雑音床を定常音・雑音の区間から学んだか、floorFrames は無音中に
	// 雑音床を更新したフレーム数。VoicedOnset で雑音床を判定に使ってよいか
	// (起動直後の高めの初期値のままでないか) の目安にする。
	floorLearned bool
	floorFrames  int
	segLags      []int // 区間内の有声フレームの周期 (自己相関が最大の遅れ)
	// 区間内のフレームごとの判定 (segLevels と同じ並び)。MaxSegment で途中から区切るとき、
	// 前後それぞれの発話・有声の長さを数え直すのに使う。
	segSpeech         []bool
	segVoiced         []bool
	segPreroll        int  // current の先頭にある preroll のサンプル数 (segLevels の 0 番目より前)
	stationaryChecked bool // 現在の区間で定常音の判定を済ませたか
	carried           bool // 現在の区間は最大長で区切った後ろの続き (発話の途中から始まる)
	discarded         []Discard
}

// Discarded is read after capture stops; it does not change segmentation.
func (s *Segmenter) Discarded() []Discard { return append([]Discard(nil), s.discarded...) }

// New は Segmenter を生成する。
func New(opt Options) *Segmenter {
	onset := int(0.1 * float64(opt.SampleRate) / float64(opt.FrameSamples))
	if onset < 1 {
		onset = 1
	}
	return &Segmenter{
		opt:         opt,
		onsetFrames: onset,
		prerollMax:  int(opt.Preroll.Seconds() * float64(opt.SampleRate)),
		noiseFloor:  initialFloor(opt),
		// 短い返答の語尾を認識できるよう、末尾を 400ms 残す。
		keepTailSamp: int64(0.4 * float64(opt.SampleRate)),
	}
}

func initialFloor(opt Options) float64 {
	if opt.InitialFloor > 0 {
		return opt.InitialFloor
	}
	return opt.AbsThreshold
}

// rms は 1 フレームの実効値を 0..1 で返す。
func rms(frame []int16) float64 {
	if len(frame) == 0 {
		return 0
	}
	var sum float64
	for _, s := range frame {
		v := float64(s) / 32768.0
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(frame)))
}

func (s *Segmenter) threshold() float64 {
	t := s.noiseFloor * s.opt.FloorRatio
	return math.Max(t, s.opt.AbsThreshold)
}

func (s *Segmenter) samplesToDur(n int64) time.Duration {
	return time.Duration(float64(n) / float64(s.opt.SampleRate) * float64(time.Second))
}

func (s *Segmenter) durToSamples(d time.Duration) int64 {
	return int64(d.Seconds() * float64(s.opt.SampleRate))
}

// Push は 1 フレーム分の PCM を与え、発生したイベントを返す。
// frame の長さは Options.FrameSamples を想定する。
func (s *Segmenter) Push(frame []int16) []Event {
	var events []Event
	level := rms(frame)
	if s.opt.MinVoiced > 0 {
		defer func() { s.prevFrame = append(s.prevFrame[:0], frame...) }()
	}
	s.totalSamp += int64(len(frame))
	voiced := false
	if s.opt.MinVoiced > 0 && (s.inSpeech || s.opt.VoicedOnset) &&
		level > s.opt.AbsThreshold && len(s.prevFrame) == len(frame) {
		win := append(append(make([]int16, 0, 2*len(frame)), s.prevFrame...), frame...)
		r, lag := voicingLag(win)
		voiced = r >= voicedThreshold
		if voiced && s.inSpeech {
			s.segLags = append(s.segLags, lag)
		}
	}
	speech := level > s.threshold()
	if s.opt.VoicedOnset && voiced && (!s.floorReliable() || level > s.noiseFloor*voicedFloorRatio) {
		// 母音のように周期を持つ音は、雑音床の FloorRatio 倍に届かなくても発話とみなす。
		// 雑音は周期を持たないので、雑音と同程度の小さい声だけを拾える。
		// ただし電源ハムやファンの唸りのように周期を持つ定常音もあるため、雑音床が
		// 信頼できるようになってからは、雑音床より少し大きいことも求める。
		speech = true
	}

	if !s.inSpeech {
		// 無音中のみ雑音フロアを更新する (発話で引き上げられないように)。
		if !speech {
			rate := 0.005
			if s.opt.InitialFloor > 0 && level < s.noiseFloor {
				// 下げる方向だけ速く追従する。はっきり静かなとき (雑音床の半分未満、
				// 定常雑音の揺らぎではまず起きない) は約 0.2 秒で下げる。
				rate = 0.02
				if level < s.noiseFloor/2 {
					rate = 0.1
				}
			}
			s.noiseFloor = (1-rate)*s.noiseFloor + rate*level
			if s.noiseFloor < 1e-6 {
				s.noiseFloor = 1e-6
			}
			s.floorFrames++
		}
		s.appendPreroll(frame)

		if speech {
			s.onsetCount++
			if s.onsetCount == 1 {
				s.speechLevel = level
			} else {
				s.speechLevel = 0.5*s.speechLevel + 0.5*level
			}
			if s.onsetCount >= s.onsetFrames {
				s.beginSpeech()
			}
		} else {
			s.onsetCount = 0
		}
		return events
	}

	// 発話中
	s.current = append(s.current, frame...)
	if speech && s.opt.ReleaseRatio > 0 {
		// 話し声より十分小さい音は、下限しきい値を超えていても無音とみなす。
		speech = level > s.speechLevel*s.opt.ReleaseRatio
		if speech && (voiced || s.opt.MinVoiced == 0) {
			// 時定数は約 20 フレーム (20ms フレームで約 0.4 秒)。
			// 有声音の判定が有効なら母音のフレームだけで更新する。キーボードの打鍵のような
			// 大きく周期を持たない音で基準が上がり、続く小さめの語を無音とみなさないため。
			s.speechLevel = 0.95*s.speechLevel + 0.05*level
		}
	}
	if speech {
		s.silentCount = 0
		s.speechSamp += int64(len(frame))
	} else {
		s.silentCount++
	}
	s.segLevels = append(s.segLevels, level)
	s.segSpeech = append(s.segSpeech, speech)
	s.segVoiced = append(s.segVoiced, voiced && speech)
	if s.opt.MinVoiced > 0 {
		if voiced && speech {
			s.voicedSamp += int64(len(frame))
		}
		if s.unvoicedTooLong() || s.stationaryTooLong() {
			// 母音を含まないまま、または音量の起伏がないまま長く続く区間は雑音とみなして捨て、その音量を
			// 雑音床として学ぶ。雑音床は無音中にしか更新しないため、雑音が
			// 「雑音床×FloorRatio」を一度超えると (起動直後・空調が入った等)
			// 雑音を発話とみなし続けて抜け出せなくなるのを防ぐ。
			s.learnFloorFromSegment()
			s.finish()
			return events
		}
	}

	hangoverFrames := int(s.opt.SilenceHangover.Seconds() * float64(s.opt.SampleRate) / float64(s.opt.FrameSamples))
	segLen := int64(len(s.current))

	switch {
	case s.silentCount >= hangoverFrames:
		if ev, ok := s.finish(); ok {
			events = append(events, ev)
		}
	case segLen >= s.durToSamples(s.opt.MaxSegment):
		// 長すぎる発話は区切って確定させ、そのまま次の区間を継続する。
		if s.opt.SplitSearch > 0 {
			if ev, ok := s.splitAtQuietest(); ok {
				events = append(events, ev)
			}
			break
		}
		if ev, ok := s.finish(); ok {
			events = append(events, ev)
		}
		s.beginSpeech()
	case s.opt.ShowInterim && s.totalSamp >= s.nextInterm && s.voicedEnough():
		events = append(events, Event{
			Kind:  Interim,
			Audio: append([]int16(nil), s.current...),
			Start: s.samplesToDur(s.segStart),
			End:   s.samplesToDur(s.totalSamp),
		})
		s.nextInterm = s.totalSamp + s.durToSamples(s.opt.InterimInterval)
	}
	return events
}

func (s *Segmenter) appendPreroll(frame []int16) {
	s.preroll = append(s.preroll, frame...)
	if over := len(s.preroll) - s.prerollMax; over > 0 {
		s.preroll = append(s.preroll[:0], s.preroll[over:]...)
	}
}

func (s *Segmenter) beginSpeech() {
	s.inSpeech = true
	s.onsetCount = 0
	s.silentCount = 0
	s.current = append([]int16(nil), s.preroll...)
	s.preroll = s.preroll[:0]
	s.speechSamp = 0
	s.voicedSamp = 0
	s.segLevels = s.segLevels[:0]
	s.segLags = s.segLags[:0]
	s.segSpeech = s.segSpeech[:0]
	s.segVoiced = s.segVoiced[:0]
	s.segPreroll = len(s.current)
	s.stationaryChecked = false
	s.carried = false
	s.segStart = s.totalSamp - int64(len(s.current))
	if s.segStart < 0 {
		s.segStart = 0
	}
	s.nextInterm = s.totalSamp + s.durToSamples(s.opt.InterimAfter)
}

// finish は現在の区間を確定する。短すぎる場合は破棄して ok=false を返す。
func (s *Segmenter) finish() (Event, bool) {
	audio := s.current
	start := s.segStart
	speech := s.speechSamp
	voiced := s.voicedSamp
	carried := s.carried
	trailing := int64(s.silentCount) * int64(s.opt.FrameSamples)
	// 録音の終了などで unvoicedAbort より短いまま確定する区間も、定常音だけなら捨てる。
	stationary := s.opt.VoicedOnset && s.levelsStationary(stationaryMinFrames)
	if stationary {
		s.learnFloorFromSegment()
	}

	s.inSpeech = false
	s.current = nil
	s.silentCount = 0
	s.onsetCount = 0
	s.speechSamp = 0
	s.voicedSamp = 0
	s.carried = false
	s.preroll = s.preroll[:0]

	// 最大長で区切った後ろの続きは、短く終わっても捨てない。前の区間と合わせて
	// 1 つの発話なので、ここで捨てると発話の末尾が欠ける。発話を 1 フレームも
	// 含まない (区切った後は無音だけ) なら、失う発話はないので捨てる。
	short := speech < s.durToSamples(s.opt.MinSpeech) ||
		s.opt.MinVoiced > 0 && voiced < s.durToSamples(s.opt.MinVoiced)
	if carried && speech > 0 {
		short = false
	}
	// 発話そのものの長さで足切りする (preroll や後続無音は数えない)。
	// 有声音の判定が有効なら、母音を含まない区間 (息・物音) も捨てる。
	if short || stationary {
		s.discarded = append(s.discarded, Discard{
			Start: s.samplesToDur(start), End: s.samplesToDur(start + int64(len(audio))),
			Samples: len(audio), SpeechSamples: speech,
		})
		return Event{}, false
	}
	// 末尾の無音は keepTailSamp を残して削る。
	if cut := trailing - s.keepTailSamp; cut > 0 && cut < int64(len(audio)) {
		audio = audio[:int64(len(audio))-cut]
	}
	return Event{
		Kind:  Final,
		Audio: audio,
		Start: s.samplesToDur(start),
		End:   s.samplesToDur(start + int64(len(audio))),
	}, true
}

// unvoicedAbort は母音を含まない区間を雑音とみなすまでの長さ。
// 話し声なら preroll を含め 1.5 秒以内にほぼ必ず母音が現れる。
const unvoicedAbort = 1500 * time.Millisecond

func (s *Segmenter) unvoicedTooLong() bool {
	return int64(len(s.current)) >= s.durToSamples(unvoicedAbort) &&
		s.voicedSamp < s.durToSamples(s.opt.MinVoiced)
}

// learnFloorFromSegment は雑音とみなした区間のフレーム音量の中央値を雑音床にする。
// 雑音床より小さい定常音 (起動直後の高めの初期値のまま鳴り続けるハム等) なら下げる。
// 中央値を使うのは、キーボードの打鍵のような短く大きい音で跳ね上がらないため。
func (s *Segmenter) learnFloorFromSegment() {
	if len(s.segLevels) == 0 {
		return
	}
	lv := append([]float64(nil), s.segLevels...)
	sort.Float64s(lv)
	s.noiseFloor = lv[len(lv)/2]
	s.floorLearned = true
}

// voicedFloorRatio は、雑音床が信頼できるとき VoicedOnset に求める雑音床との比 (約 0.4 dB)。
// 雑音床は定常音の音量に上から近づくので、定常音そのものはこの比を超えにくい。
// 比を大きくすると雑音に埋もれた小さい声の語が抜ける (1.25 で評価 CER が有意に悪化)。
const voicedFloorRatio = 1.05

// stationaryMinFrames は確定時に定常音かを判定するのに必要なフレーム数 (0.5 秒)。
const stationaryMinFrames = 25

// stationaryRatio は、区間のフレーム音量の上位 10% と下位 10% の比がこれ未満なら
// 定常音 (ハム・ファン) とみなす値 (約 1.6 dB)。話し声は音節ごとに音量が上下する。
const stationaryRatio = 1.2

// floorReliableFrames は、無音中にこのフレーム数 (1 秒) 雑音床を更新すれば、
// 雑音床が入力に追従したとみなす数。高めの初期値からは、静かな入力なら約 0.2 秒の
// 時定数で下がる。経過時間では判定しない (起動直後から話し続けると、雑音床が
// 初期値のまま「信頼できる」ことになり、小さい声が途中で消えるため)。
const floorReliableFrames = 50

// floorReliable は雑音床が入力から学んだ値になっているか。InitialFloor を使わない
// 場合は従来どおり常に信頼する。
func (s *Segmenter) floorReliable() bool {
	return s.opt.InitialFloor == 0 || s.floorLearned || s.floorFrames >= floorReliableFrames
}

// stationaryTooLong は、区間が unvoicedAbort の長さに達した時点で一度だけ、
// 音量の起伏がほとんどない (周期を持つ定常音とみられる) かを判定する。
func (s *Segmenter) stationaryTooLong() bool {
	if !s.opt.VoicedOnset || s.stationaryChecked ||
		int64(len(s.current)) < s.durToSamples(unvoicedAbort) {
		return false
	}
	s.stationaryChecked = true
	return s.levelsStationary(10)
}

// levelsStationary は区間が定常的な周期音 (電源ハム・ファンの唸り) か。
// 音量の起伏がない (上位 10% と下位 10% の比が stationaryRatio 未満) うえに、
// 周期も一定 (有声フレームの 9 割以上で、周期が中央値から 1 サンプル以内) なら定常音とする。
// 「えーー」のような持続母音は音量の起伏が小さくても、声の高さが揺らぐので残す。
func (s *Segmenter) levelsStationary(minFrames int) bool {
	if len(s.segLevels) < minFrames || len(s.segLags) < minFrames/2 {
		return false
	}
	lv := append([]float64(nil), s.segLevels...)
	sort.Float64s(lv)
	lo, hi := lv[len(lv)/10], lv[len(lv)*9/10]
	if lo <= 0 || hi >= lo*stationaryRatio {
		return false
	}
	lags := append([]int(nil), s.segLags...)
	sort.Ints(lags)
	med, near := lags[len(lags)/2], 0
	for _, l := range lags {
		if l >= med-1 && l <= med+1 {
			near++
		}
	}
	return near*10 >= len(lags)*9
}

// voicedEnough は有声音の判定が無効か、現在の区間が必要な有声音を含むか。
// 雑音だけの区間で暫定表示を出さないために使う (確定時は finish で捨てる)。
func (s *Segmenter) voicedEnough() bool {
	return s.opt.MinVoiced == 0 || s.voicedSamp >= s.durToSamples(s.opt.MinVoiced)
}

// Flush は終了時に残っている発話区間を確定させる。
func (s *Segmenter) Flush() (Event, bool) {
	if !s.inSpeech {
		return Event{}, false
	}
	return s.finish()
}

// quietWindowFrames は区切り位置を探すときに平均する音量の幅 (5 フレーム = 100ms)。
const quietWindowFrames = 5

// splitAtQuietest は MaxSegment に達した区間を、手前 SplitSearch の幅で 100ms の平均音量が
// 最も小さい位置 (語の切れ目) で区切る。前を確定区間として返し、後ろは次の区間の先頭として
// 発話を続ける。音声は前後どちらかに入る (前半の末尾の無音は通常の確定と同じく削る)。
func (s *Segmenter) splitAtQuietest() (Event, bool) {
	n := len(s.segLevels)
	frameDur := float64(s.opt.FrameSamples) / float64(s.opt.SampleRate)
	lo := n - int(s.opt.SplitSearch.Seconds()/frameDur)
	// 前半では切らない。--split-search が最大長以上でも、区間の頭だけが
	// 短すぎて捨てられる (音声を失う) ことがないようにする。
	if lo < n/2 {
		lo = n / 2
	}
	if lo < quietWindowFrames {
		lo = quietWindowFrames
	}
	cut := n // 探す範囲が無ければ MaxSegment ちょうどで切る
	best := math.Inf(1)
	for k := lo; k+quietWindowFrames/2 < n; k++ {
		var sum float64
		for _, v := range s.segLevels[k-quietWindowFrames/2 : k+quietWindowFrames/2+1] {
			sum += v
		}
		// 同じ音量なら後ろ (区間を長く保つ側) を選ぶ。
		if sum <= best {
			best, cut = sum, k
		}
	}
	off := s.segPreroll + cut*s.opt.FrameSamples
	if off >= len(s.current) {
		ev, ok := s.finish()
		s.beginSpeech()
		return ev, ok
	}

	tail := append([]int16(nil), s.current[off:]...)
	tailLevels := append([]float64(nil), s.segLevels[cut:]...)
	tailSpeech := append([]bool(nil), s.segSpeech[cut:]...)
	tailVoiced := append([]bool(nil), s.segVoiced[cut:]...)
	count := func(flags []bool) int64 {
		var c int64
		for _, f := range flags {
			if f {
				c += int64(s.opt.FrameSamples)
			}
		}
		return c
	}
	trailingSilent := func(flags []bool) int {
		c := 0
		for i := len(flags) - 1; i >= 0 && !flags[i]; i-- {
			c++
		}
		return c
	}
	start := s.segStart
	nextInterm := s.nextInterm
	speechLevel := s.speechLevel

	// 前半を確定する (破棄の判定は通常の確定と同じ)。
	s.current = s.current[:off]
	s.segLevels = s.segLevels[:cut]
	s.segSpeech = s.segSpeech[:cut]
	s.segVoiced = s.segVoiced[:cut]
	s.speechSamp = count(s.segSpeech)
	s.voicedSamp = count(s.segVoiced)
	s.silentCount = trailingSilent(s.segSpeech)
	ev, ok := s.finish()

	// 後半を新しい区間として続ける。
	s.inSpeech = true
	s.onsetCount = 0
	s.current = tail
	s.segStart = start + int64(off)
	s.segPreroll = 0
	s.segLevels = append(s.segLevels[:0], tailLevels...)
	s.segSpeech = append(s.segSpeech[:0], tailSpeech...)
	s.segVoiced = append(s.segVoiced[:0], tailVoiced...)
	s.segLags = s.segLags[:0]
	s.speechSamp = count(tailSpeech)
	s.voicedSamp = count(tailVoiced)
	s.silentCount = trailingSilent(tailSpeech)
	s.stationaryChecked = false
	// 前半を確定できたときだけ続きとして扱う (前半が雑音として捨てられたなら続きも雑音)。
	s.carried = ok
	s.speechLevel = speechLevel
	s.nextInterm = nextInterm
	return ev, ok
}
