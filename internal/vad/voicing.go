package vad

import "math"

// voicedThreshold は有声とみなす周期性の下限。雑音 (ブラウン・ピンク・息・
// キーボード・ハム) は 0.3 未満、話し声のフレームの多くは 0.3–0.8 に分布する。
const voicedThreshold = 0.4

// voicing は音声の周期性 (有声らしさ) を 0..1 で返す。
//
// 声帯の振動で生じる母音などは、ピッチ周期 (約 2.5–12.5 ms) で波形が繰り返す。
// 空調・ブラウンノイズ・息のような雑音には周期が無い。正規化した自己相関の
// 最大値で判定し、低域の雑音で値が高くならないよう 1 次の高域強調をかける。
func voicing(x []int16) float64 {
	r, _ := voicingLag(x)
	return r
}

// voicingLag は voicing と、自己相関が最大になった遅れ (サンプル数) を返す。
// 遅れは周期の目安で、電源ハムのような定常音では毎フレーム同じ値になる。
func voicingLag(x []int16) (float64, int) {
	const minLag, maxLag = 40, 200 // 400 Hz – 80 Hz (16 kHz)
	if len(x) < 2*maxLag {
		return 0, 0
	}
	y := make([]float64, len(x)-1)
	var mean float64
	for i := 1; i < len(x); i++ {
		y[i-1] = float64(x[i]) - 0.97*float64(x[i-1])
		mean += y[i-1]
	}
	mean /= float64(len(y))
	for i := range y {
		y[i] -= mean
	}
	n := len(y) - maxLag
	var e0 float64
	for i := 0; i < n; i++ {
		e0 += y[i] * y[i]
	}
	if e0 == 0 {
		return 0, 0
	}
	best, bestLag := 0.0, 0
	for lag := minLag; lag <= maxLag; lag++ {
		var c, e1 float64
		for i := 0; i < n; i++ {
			c += y[i] * y[i+lag]
			e1 += y[i+lag] * y[i+lag]
		}
		if e1 == 0 {
			continue
		}
		if r := c / math.Sqrt(e0*e1); r > best {
			best, bestLag = r, lag
		}
	}
	return best, bestLag
}
