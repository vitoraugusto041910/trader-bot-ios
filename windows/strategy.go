package main

import (
	"fmt"
	"math"
)

type SignalEval struct {
	ShouldBuy    bool
	StrategyName string
	Regime       string
	ADX          float64
	RSI          float64
	Reason       string
	Readiness    float64 // 0..100
	SLPct        float64
	TPPct        float64
	TrailActPct  float64
	TrailDistPct float64
	MaxHoldMin   int
}

func calcEMA(vals []float64, period int) []float64 {
	n := len(vals)
	out := make([]float64, n)
	if n == 0 {
		return out
	}
	k := 2.0 / float64(period+1)
	out[0] = vals[0]
	for i := 1; i < n; i++ {
		out[i] = vals[i]*k + out[i-1]*(1.0-k)
	}
	return out
}

func calcRSI(closes []float64, period int) float64 {
	n := len(closes)
	if n <= period {
		return 50.0
	}
	var gains, losses float64
	for i := 1; i <= period; i++ {
		diff := closes[i] - closes[i-1]
		if diff > 0 {
			gains += diff
		} else {
			losses -= diff
		}
	}
	avgGain := gains / float64(period)
	avgLoss := losses / float64(period)
	for i := period + 1; i < n; i++ {
		diff := closes[i] - closes[i-1]
		g, l := 0.0, 0.0
		if diff > 0 {
			g = diff
		} else {
			l = -diff
		}
		avgGain = (avgGain*float64(period-1) + g) / float64(period)
		avgLoss = (avgLoss*float64(period-1) + l) / float64(period)
	}
	if avgLoss == 0 {
		if avgGain == 0 {
			return 50.0
		}
		return 100.0
	}
	rs := avgGain / avgLoss
	return 100.0 - (100.0 / (1.0 + rs))
}

func calcBB(closes []float64, period int, k float64) (mid, upper, lower, width float64) {
	n := len(closes)
	if n < period {
		if n == 0 {
			return 0, 0, 0, 0
		}
		c := closes[n-1]
		return c, c, c, 0
	}
	slice := closes[n-period:]
	sum := 0.0
	for _, v := range slice {
		sum += v
	}
	mid = sum / float64(period)
	varSq := 0.0
	for _, v := range slice {
		d := v - mid
		varSq += d * d
	}
	std := math.Sqrt(varSq / float64(period))
	upper = mid + k*std
	lower = mid - k*std
	if mid > 0 {
		width = (upper - lower) / mid
	}
	return
}

func calcADX(candles []Candle, period int) float64 {
	n := len(candles)
	if n < period*2+2 {
		return 22.0
	}
	tr := make([]float64, n)
	plusDM := make([]float64, n)
	minusDM := make([]float64, n)
	for i := 1; i < n; i++ {
		h, l, pc := candles[i].High, candles[i].Low, candles[i-1].Close
		tr[i] = math.Max(h-l, math.Max(math.Abs(h-pc), math.Abs(l-pc)))
		up := candles[i].High - candles[i-1].High
		dn := candles[i-1].Low - candles[i].Low
		if up > dn && up > 0 {
			plusDM[i] = up
		}
		if dn > up && dn > 0 {
			minusDM[i] = dn
		}
	}
	smTR, smP, smM := 0.0, 0.0, 0.0
	for i := 1; i <= period; i++ {
		smTR += tr[i]
		smP += plusDM[i]
		smM += minusDM[i]
	}
	var dxList []float64
	for i := period + 1; i < n; i++ {
		smTR = smTR - smTR/float64(period) + tr[i]
		smP = smP - smP/float64(period) + plusDM[i]
		smM = smM - smM/float64(period) + minusDM[i]
		if smTR <= 0 {
			continue
		}
		pdi := 100.0 * smP / smTR
		mdi := 100.0 * smM / smTR
		denom := pdi + mdi
		if denom > 0 {
			dxList = append(dxList, 100.0*math.Abs(pdi-mdi)/denom)
		}
	}
	if len(dxList) < period {
		return 22.0
	}
	adx := 0.0
	for i := 0; i < period; i++ {
		adx += dxList[i]
	}
	adx /= float64(period)
	for i := period; i < len(dxList); i++ {
		adx = (adx*float64(period-1) + dxList[i]) / float64(period)
	}
	return adx
}

// closedCandles drops the still-forming candle: if the last candle opened inside the
// current bucket [floor(now/step)*step, ...), it is unfinished and must not be evaluated.
func closedCandles(c []Candle, stepSec, now int64) []Candle {
	if len(c) == 0 {
		return c
	}
	bucket := (now / stepSec) * stepSec
	if c[len(c)-1].TS >= bucket {
		return c[:len(c)-1]
	}
	return c
}

// evaluateSolTrendGate checks the last CLOSED SOL 1h candle with the Mediano gate (v2.2 rules).
func evaluateSolTrendGate(sol1h []Candle) (bool, string) {
	return evaluateSolTrendGateP(sol1h, profileFor(DefaultProfile))
}

// evaluateSolTrendGateP applies the profile gate on the last CLOSED SOL 1h candle:
//
//	Conservador (strict): SOL > EMA20 && ret4h > -1.0%
//	Mediano (balanced):   SOL > EMA20 || ret4h > -2.0%
//	Arriscado (relaxed):  SOL > EMA20 || ret4h > -3.5%
func evaluateSolTrendGateP(sol1h []Candle, p RiskProfile) (bool, string) {
	n := len(sol1h)
	if n < 21 {
		return true, "SOL 1h: OK (aquecendo)"
	}
	closes := make([]float64, n)
	for i, c := range sol1h {
		closes[i] = c.Close
	}
	ema20 := calcEMA(closes, 20)
	cNow := closes[n-1]
	ret4h := 0.0
	if n >= 5 && closes[n-5] > 0 {
		ret4h = (cNow/closes[n-5] - 1.0) * 100.0
	}
	aboveEMA := cNow > ema20[n-1]
	ok := aboveEMA || ret4h > p.SolRet4h
	if p.SolStrict {
		ok = aboveEMA && ret4h > p.SolRet4h
	}
	if ok {
		return true, fmt.Sprintf("SOL 1h fechada OK (4h %+.2f%%)", ret4h)
	}
	return false, fmt.Sprintf("SOL 1h fechada em queda (4h %+.2f%% · bloqueado)", ret4h)
}

// evaluateMemeSniper1h — Engine A (v2, closed candles only).
// candles1h MUST already exclude the forming candle (see closedCandles).
// Last CLOSED 1h close > highest high of previous 20 closed 1h candles,
// closed volume >= 1.6x SMA(20) of previous 20 closed candles, SOL closed gate.
// SL 4.5%, trailing activates at +4.0% and follows 3.0% below peak, max hold 48h.
func evaluateMemeSniper1h(candles1h []Candle, solGateOK bool) SignalEval {
	return evaluateMemeSniper1hP(candles1h, solGateOK, profileFor(DefaultProfile))
}

// evaluateMemeSniper1hP — Engine A with the profile parameters (lookback, volume mult, exits).
// Volume is always compared with SMA(20) of the previous 20 closed candles.
func evaluateMemeSniper1hP(candles1h []Candle, solGateOK bool, p RiskProfile) SignalEval {
	ev := SignalEval{
		StrategyName: "Meme Sniper",
		Regime:       "Meme 1h BO20",
		SLPct:        p.SniperSL,
		TPPct:        0.0,
		TrailActPct:  p.SniperTrailAct,
		TrailDistPct: p.SniperTrailDist,
		MaxHoldMin:   48 * 60,
	}
	n := len(candles1h)
	if n < 22 {
		ev.Reason = "aguardando velas 1h fechadas"
		ev.Readiness = 15
		return ev
	}
	closes := make([]float64, n)
	for i, c := range candles1h {
		closes[i] = c.Close
	}
	ev.RSI = calcRSI(closes, 14)
	ev.ADX = calcADX(candles1h, 14)

	cur := candles1h[n-1] // last CLOSED candle
	high20 := 0.0
	lb := p.SniperLookback
	for i := n - 1 - lb; i < n-1; i++ {
		if candles1h[i].High > high20 {
			high20 = candles1h[i].High
		}
	}
	volSum := 0.0
	for i := n - 21; i < n-1; i++ {
		volSum += candles1h[i].Volume
	}
	avgVol := volSum / 20.0
	volRatio := 1.0
	if avgVol > 0 {
		volRatio = cur.Volume / avgVol
	}

	if !solGateOK {
		ev.Regime = "SOL Gate Bloq."
		ev.Readiness = 15
		ev.Reason = fmt.Sprintf("SOL 1h fechada em queda forte (proteção) · vol fech. %.1fx", volRatio)
		return ev
	}

	if high20 > 0 && cur.Close > high20 && (avgVol == 0 || volRatio >= p.SniperVolMult) {
		ev.ShouldBuy = true
		ev.Reason = fmt.Sprintf("Rompimento %dh (vela fechada) · vol fech. %.1fx · trail +%.1f%%/%.1f%%", lb, volRatio, p.SniperTrailAct, p.SniperTrailDist)
		ev.Readiness = 96
		return ev
	}

	distPct := 0.0
	if high20 > 0 && cur.Close < high20 {
		distPct = (high20 - cur.Close) / high20 * 100.0
	}
	readiness := math.Max(18, 78-distPct*10)
	if volRatio >= 1.3 {
		readiness += 8
	}
	ev.Readiness = math.Min(82, readiness)
	ev.Reason = fmt.Sprintf("esp. romp. %dh (-%.2f%%) · vol fech. %.1fx", lb, distPct, volRatio)
	return ev
}

// evaluateBounce15m — Engine B (v2, closed candles only).
// candles15m MUST already exclude the forming candle.
// Last CLOSED 15m candle: low <= lower BB(20,2); RSI14 <= 25 on it or the previous closed candle;
// close > open AND close > previous closed close. SL -1.5%, no TP, max hold 12h.
func evaluateBounce15m(candles15m []Candle) SignalEval {
	return evaluateBounce15mP(candles15m, profileFor(DefaultProfile))
}

// evaluateBounce15mP — Engine B with the profile RSI threshold and exits.
func evaluateBounce15mP(candles15m []Candle, p RiskProfile) SignalEval {
	ev := SignalEval{
		StrategyName: "Bounce 15m",
		Regime:       "Bounce 15m",
		SLPct:        p.BounceSL,
		TPPct:        0.0,
		MaxHoldMin:   p.BounceMaxHold,
	}
	n := len(candles15m)
	if n < 25 {
		ev.Reason = "aguardando velas 15m fechadas"
		ev.Readiness = 15
		return ev
	}
	closes := make([]float64, n)
	for i, c := range candles15m {
		closes[i] = c.Close
	}
	rsiNow := calcRSI(closes, 14)
	rsiPrev := calcRSI(closes[:n-1], 14)
	ev.RSI = rsiNow
	_, _, lowerNow, _ := calcBB(closes, 20, 2.0)

	cur := candles15m[n-1]
	prev := candles15m[n-2]
	touch := cur.Low <= lowerNow
	oversold := rsiNow <= p.BounceRSI || rsiPrev <= p.BounceRSI
	green := cur.Close > cur.Open && cur.Close > prev.Close

	if touch && oversold && green {
		ev.ShouldBuy = true
		ev.Reason = fmt.Sprintf("Bounce BB inf. · RSI14 %.1f · vela 15m fechada verde", rsiNow)
		ev.Readiness = 95
		return ev
	}
	readiness := 25.0
	if rsiNow < 45 {
		readiness += (45 - rsiNow) * 1.8
	}
	if touch {
		readiness += 10
	}
	ev.Readiness = math.Min(80, math.Max(15, readiness))
	why := "esp. toque BB inf."
	if touch && !oversold {
		why = fmt.Sprintf("tocou BB mas RSI > %.0f", p.BounceRSI)
	} else if touch && oversold && !green {
		why = "sobrevendido, esp. vela verde"
	}
	ev.Reason = fmt.Sprintf("Bounce 15m · RSI14 %.1f · %s", rsiNow, why)
	return ev
}

// evaluateFast1m — Rápido (1m) v2.2 (closed 1m candles only).
// candles1m MUST already exclude the forming 1m candle.
// Setup A (1m Momentum Breakout): close > highest high of previous 10 closed candles; close > open;
//
//	volume >= 1.5 * SMA(10) of previous 10 closed candles; EMA(5) > EMA(13).
//
// Setup B (1m Oversold Snapback): RSI(14) <= 25 on current or previous closed candle; low <= lower BB(20,2);
//
//	close > open; close > previous close.
//
// Exits: SL -1.2%, TP +1.8%, trailing activates at +1.1% trailing 0.55% below peak, max hold 30 min.
func evaluateFast1m(candles1m []Candle) SignalEval {
	return evaluateFast1mP(candles1m, profileFor(DefaultProfile))
}

// evaluateFast1mP — Rápido (1m) with the profile parameters (lookback, volume mult, RSI, exits).
// Volume is always compared with SMA(10) of the previous 10 closed candles.
func evaluateFast1mP(candles1m []Candle, p RiskProfile) SignalEval {
	ev := SignalEval{
		StrategyName: "Rápido 1m",
		Regime:       "Rápido 1m",
		SLPct:        p.FastSL,
		TPPct:        p.FastTP,
		TrailActPct:  p.FastTrailAct,
		TrailDistPct: p.FastTrailDist,
		MaxHoldMin:   p.FastMaxHold,
	}
	n := len(candles1m)
	if n < 25 {
		ev.Reason = "aguardando velas 1m fechadas"
		ev.Readiness = 15
		return ev
	}
	closes := make([]float64, n)
	for i, c := range candles1m {
		closes[i] = c.Close
	}
	cur := candles1m[n-1]
	prev := candles1m[n-2]
	green := cur.Close > cur.Open

	// Setup A
	lb := p.FastLookback
	hh := candles1m[n-1-lb].High
	for i := n - 1 - lb; i < n-1; i++ {
		if candles1m[i].High > hh {
			hh = candles1m[i].High
		}
	}
	volSum := 0.0
	for i := n - 11; i < n-1; i++ {
		volSum += candles1m[i].Volume
	}
	volSMA := volSum / 10.0
	volRatio := 0.0
	if volSMA > 0 {
		volRatio = cur.Volume / volSMA
	}
	ema5 := calcEMA(closes, 5)
	ema13 := calcEMA(closes, 13)
	breakout := cur.Close > hh
	volOK := volSMA > 0 && cur.Volume >= p.FastVolMult*volSMA
	trendUp := ema5[n-1] > ema13[n-1]
	setupA := breakout && green && volOK && trendUp

	// Setup B
	rsiNow := calcRSI(closes, 14)
	rsiPrev := calcRSI(closes[:n-1], 14)
	ev.RSI = rsiNow
	_, _, lowerNow, _ := calcBB(closes, 20, 2.0)
	oversold := rsiNow <= p.FastRSI || rsiPrev <= p.FastRSI
	touch := cur.Low <= lowerNow
	snapGreen := green && cur.Close > prev.Close
	setupB := oversold && touch && snapGreen

	if setupA {
		ev.ShouldBuy = true
		ev.Reason = fmt.Sprintf("Rompimento 1m (%d velas) · vol fech. %.1fx · EMA5>EMA13", lb, volRatio)
		ev.Readiness = 95
		return ev
	}
	if setupB {
		ev.ShouldBuy = true
		ev.Reason = fmt.Sprintf("Snapback 1m BB inf. · RSI14 %.1f · vela 1m fechada verde", rsiNow)
		ev.Readiness = 95
		return ev
	}
	readiness := 20.0
	if hh > 0 && cur.Close > 0 {
		dist := (hh/cur.Close - 1.0) * 100.0
		if dist < 0 {
			dist = 0
		}
		readiness = math.Max(20, 70-dist*30)
	}
	if volRatio >= p.FastVolMult {
		readiness += 6
	}
	if trendUp {
		readiness += 6
	}
	if rsiNow < 40 {
		readiness = math.Max(readiness, 25+(40-rsiNow)*2.5)
	}
	ev.Readiness = math.Min(82, readiness)
	why := fmt.Sprintf("esp. rompimento %d velas 1m", lb)
	if breakout && !volOK {
		why = "rompeu, vol fraco"
	} else if breakout && volOK && !trendUp {
		why = "rompeu, EMA5<=EMA13"
	} else if breakout && !green {
		why = "rompeu, vela vermelha"
	} else if touch && oversold && !snapGreen {
		why = "sobrevendido, esp. vela verde"
	} else if rsiNow <= 30 {
		why = "esp. toque BB inf."
	}
	ev.Reason = fmt.Sprintf("Rápido 1m · RSI14 %.1f · vol fech. %.1fx · %s", rsiNow, volRatio, why)
	return ev
}
