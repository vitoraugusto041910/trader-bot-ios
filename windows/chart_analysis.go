package main

import (
	"fmt"
	"math"
)

const (
	TrendUp      = "Alta"
	TrendFlat    = "Lateral"
	TrendDown    = "Baixa"

	VerdictBuy   = "COMPRAR"
	VerdictWait  = "AGUARDAR"
	VerdictAvoid = "EVITAR"
	VerdictHold  = "MANTER"
	VerdictSell  = "VENDER"

	PatternNone       = "Sem padrão"
	PatternBreakout   = "Rompimento c/ volume"
	PatternEngulfBull = "Engolfo de alta"
	PatternRejectSupp = "Rejeição no suporte"
	PatternPullback   = "Pullback na EMA21"
	PatternExhaustion = "Exaustão no topo"
	PatternBreakdown  = "Perda de estrutura"

	SellReasonExhaustion = "VENDA (exaustão no gráfico)"
	SellReasonBreakdown  = "VENDA (perda de estrutura)"
)

type pivotLevel struct {
	price  float64
	weight float64
}

func closesOf(candles []Candle) []float64 {
	out := make([]float64, len(candles))
	for i, c := range candles {
		out[i] = c.Close
	}
	return out
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round2(v float64) float64 {
	return math.Round(v*100.0) / 100.0
}

// detectSwingPivots returns swing high and swing low prices using a symmetric lookback window.
func detectSwingPivots(candles []Candle, lookback int) (highs []float64, lows []float64) {
	n := len(candles)
	if n < lookback*2+1 {
		return nil, nil
	}
	for i := lookback; i < n-lookback; i++ {
		hi := candles[i].High
		lo := candles[i].Low
		isHigh := true
		isLow := true
		strictHigh := false
		strictLow := false
		for j := i - lookback; j <= i+lookback; j++ {
			if j == i {
				continue
			}
			if candles[j].High > hi {
				isHigh = false
			} else if candles[j].High < hi {
				strictHigh = true
			}
			if candles[j].Low < lo {
				isLow = false
			} else if candles[j].Low > lo {
				strictLow = true
			}
		}
		if isHigh && strictHigh {
			highs = append(highs, hi)
		}
		if isLow && strictLow {
			lows = append(lows, lo)
		}
	}
	return highs, lows
}

// swingBias compares the last two swing highs and last two swing lows.
func swingBias(highs, lows []float64) string {
	if len(highs) < 2 || len(lows) < 2 {
		return TrendFlat
	}
	hh := highs[len(highs)-1] > highs[len(highs)-2]
	lh := highs[len(highs)-1] < highs[len(highs)-2]
	hl := lows[len(lows)-1] > lows[len(lows)-2]
	ll := lows[len(lows)-1] < lows[len(lows)-2]
	if hh && hl {
		return TrendUp
	}
	if lh && ll {
		return TrendDown
	}
	return TrendFlat
}

// analyzeTimeframeTrend combines EMA9/EMA21/EMA50 alignment, EMA21 slope, and swing structure.
func analyzeTimeframeTrend(candles []Candle) (trend string, ema9Last, ema21Last, ema50Last float64, alignedBull bool) {
	n := len(candles)
	if n < 10 {
		return TrendFlat, 0, 0, 0, false
	}
	closes := closesOf(candles)
	e9 := calcEMA(closes, 9)
	e21 := calcEMA(closes, 21)
	e50 := calcEMA(closes, 50)
	ema9Last = e9[n-1]
	ema21Last = e21[n-1]
	ema50Last = e50[n-1]
	lastClose := closes[n-1]

	slopeIdx := n - 5
	if slopeIdx < 0 {
		slopeIdx = 0
	}
	slope21Pct := 0.0
	if e21[slopeIdx] > 0 {
		slope21Pct = (ema21Last - e21[slopeIdx]) / e21[slopeIdx] * 100.0
	}

	sh, sl := detectSwingPivots(candles, 2)
	sw := swingBias(sh, sl)

	bullPts := 0
	bearPts := 0
	if lastClose > ema21Last {
		bullPts++
	} else if lastClose < ema21Last {
		bearPts++
	}
	if ema9Last > ema21Last {
		bullPts++
	} else if ema9Last < ema21Last {
		bearPts++
	}
	if ema21Last > ema50Last {
		bullPts++
	} else if ema21Last < ema50Last {
		bearPts++
	}
	if slope21Pct > 0.15 {
		bullPts++
	} else if slope21Pct < -0.15 {
		bearPts++
	}
	if sw == TrendUp {
		bullPts++
	} else if sw == TrendDown {
		bearPts++
	}

	alignedBull = lastClose > ema9Last && ema9Last > ema21Last && ema21Last > ema50Last
	if bullPts >= 3 && bearPts <= 1 {
		return TrendUp, ema9Last, ema21Last, ema50Last, alignedBull
	}
	if bearPts >= 3 && bullPts <= 1 {
		return TrendDown, ema9Last, ema21Last, ema50Last, false
	}
	return TrendFlat, ema9Last, ema21Last, ema50Last, false
}

// clusterLevels groups nearby pivot prices within tolPct (e.g., 0.006 = 0.6%).
func clusterLevels(raw []pivotLevel, tolPct float64) []pivotLevel {
	var clusters []pivotLevel
	for _, lv := range raw {
		if lv.price <= 0 {
			continue
		}
		merged := false
		for i := range clusters {
			if math.Abs(clusters[i].price-lv.price)/clusters[i].price <= tolPct {
				totalW := clusters[i].weight + lv.weight
				clusters[i].price = (clusters[i].price*clusters[i].weight + lv.price*lv.weight) / totalW
				clusters[i].weight = totalW
				merged = true
				break
			}
		}
		if !merged {
			clusters = append(clusters, lv)
		}
	}
	return clusters
}

// detectSupportResistance finds nearest meaningful support & resistance from 1h + 15m swing pivots.
func detectSupportResistance(c1h, c15m []Candle, lastClose float64) (support, resistance float64) {
	var suppRaw, resRaw []pivotLevel

	slice1h := c1h
	if len(slice1h) > 48 {
		slice1h = slice1h[len(slice1h)-48:]
	}
	h1, l1 := detectSwingPivots(slice1h, 2)
	for _, p := range l1 {
		suppRaw = append(suppRaw, pivotLevel{price: p, weight: 2.0})
	}
	for _, p := range h1 {
		resRaw = append(resRaw, pivotLevel{price: p, weight: 2.0})
	}

	slice15 := c15m
	if len(slice15) > 60 {
		slice15 = slice15[len(slice15)-60:]
	}
	h15, l15 := detectSwingPivots(slice15, 2)
	for _, p := range l15 {
		suppRaw = append(suppRaw, pivotLevel{price: p, weight: 1.0})
	}
	for _, p := range h15 {
		resRaw = append(resRaw, pivotLevel{price: p, weight: 1.0})
	}

	suppClusters := clusterLevels(suppRaw, 0.006)
	resClusters := clusterLevels(resRaw, 0.006)

	// Nearest support: highest level <= lastClose * 1.003
	bestSupp := 0.0
	for _, lv := range suppClusters {
		if lv.price <= lastClose*1.003 && lv.price > bestSupp {
			bestSupp = lv.price
		}
	}
	// Nearest resistance: prefer major 1h resistance (weight >= 2) >= lastClose * 1.006; else nearest 15m pivot >= lastClose * 1.012
	bestRes := 0.0
	for _, lv := range resClusters {
		if lv.weight >= 2.0 && lv.price >= lastClose*1.006 && (bestRes == 0 || lv.price < bestRes) {
			bestRes = lv.price
		}
	}
	if bestRes <= 0 {
		for _, lv := range resClusters {
			if lv.price >= lastClose*1.012 && (bestRes == 0 || lv.price < bestRes) {
				bestRes = lv.price
			}
		}
	}

	// Fallback from recent 20-bar 15m extremes
	look := 20
	if len(c15m) < look {
		look = len(c15m)
	}
	if look > 0 {
		lo20 := c15m[len(c15m)-look].Low
		hi20 := c15m[len(c15m)-look].High
		for i := len(c15m) - look; i < len(c15m); i++ {
			if c15m[i].Low < lo20 {
				lo20 = c15m[i].Low
			}
			if c15m[i].High > hi20 {
				hi20 = c15m[i].High
			}
		}
		if bestSupp <= 0 {
			bestSupp = lo20
		}
		if bestRes <= 0 {
			if hi20 > lastClose*1.015 {
				bestRes = hi20
			} else {
				bestRes = lastClose * 1.08
			}
		}
	}
	return bestSupp, bestRes
}

func calcVolRatio(candles []Candle, lookback int) float64 {
	n := len(candles)
	if n < 2 {
		return 1.0
	}
	start := n - 1 - lookback
	if start < 0 {
		start = 0
	}
	sum := 0.0
	cnt := 0
	for i := start; i < n-1; i++ {
		sum += candles[i].Volume
		cnt++
	}
	if cnt == 0 || sum <= 0 {
		return 1.0
	}
	avg := sum / float64(cnt)
	if avg <= 0 {
		return 1.0
	}
	return candles[n-1].Volume / avg
}

func detectCandlePattern(c15m, c5m []Candle, support, distSuppPct, distResPct, ema9_15, ema21_15, rsi15, volRatio15 float64) string {
	n15 := len(c15m)
	if n15 < 14 {
		return PatternNone
	}
	c := c15m[n15-1]
	p := c15m[n15-2]
	rng := c.High - c.Low
	body := math.Abs(c.Close - c.Open)
	pBody := math.Abs(p.Close - p.Open)
	top := math.Max(c.Open, c.Close)
	bot := math.Min(c.Open, c.Close)
	upperWick := c.High - top
	lowerWick := bot - c.Low

	// Recent 10-bar low and 12-bar high (excluding last closed candle)
	lo10 := c15m[n15-11].Low
	for i := n15 - 11; i < n15-1; i++ {
		if c15m[i].Low < lo10 {
			lo10 = c15m[i].Low
		}
	}
	hi12 := c15m[n15-13].High
	for i := n15 - 13; i < n15-1; i++ {
		if c15m[i].High > hi12 {
			hi12 = c15m[i].High
		}
	}

	// 1. Breakdown below support / structure loss
	if c.Close < c.Open && rng > 0 {
		belowSupp := support > 0 && c.Close < support*0.996 && volRatio15 >= 1.15
		belowLo10 := c.Close < lo10*0.998 && (body/rng) >= 0.50 && volRatio15 >= 1.10
		if belowSupp || belowLo10 {
			return PatternBreakdown
		}
	}

	// 2. Bearish exhaustion at top (Bearish Engulfing or Shooting Star near resistance / high RSI)
	if p.Close > p.Open && c.Close < c.Open && c.Open >= p.Close*0.999 && c.Close <= p.Open*1.001 && body > pBody && rng > 0 {
		return PatternExhaustion
	}
	if rng > 0 && upperWick >= body*1.8 && (upperWick/rng) >= 0.50 && (rsi15 >= 65.0 || distResPct <= 1.5) {
		return PatternExhaustion
	}

	// 3. Bullish Breakout with volume
	if c.Close > hi12 && c.Close > c.Open && rng > 0 && (body/rng) >= 0.45 && volRatio15 >= 1.35 {
		return PatternBreakout
	}

	// 4. Bullish Engulfing
	if p.Close < p.Open && c.Close > c.Open && c.Open <= p.Close*1.001 && c.Close >= p.Open*0.999 && body >= pBody*1.05 && rng > 0 {
		return PatternEngulfBull
	}

	// 5. Lower-wick Hammer / Rejection at support
	if rng > 0 && lowerWick >= body*1.6 && (lowerWick/rng) >= 0.45 && c.Close >= c.Open*0.998 && distSuppPct <= 2.2 {
		return PatternRejectSupp
	}

	// 6. Pullback bounce near EMA21
	if ema21_15 > 0 && c.Low <= ema21_15*1.004 && c.Close > ema21_15 && c.Close > c.Open && ema9_15 >= ema21_15*0.997 {
		return PatternPullback
	}

	// 7. Secondary confirmation on 5m closed candles if 15m had no pattern
	n5 := len(c5m)
	if n5 >= 4 {
		c5 := c5m[n5-1]
		p5 := c5m[n5-2]
		r5 := c5.High - c5.Low
		b5 := math.Abs(c5.Close - c5.Open)
		pb5 := math.Abs(p5.Close - p5.Open)
		uw5 := c5.High - math.Max(c5.Open, c5.Close)
		lw5 := math.Min(c5.Open, c5.Close) - c5.Low
		if p5.Close < p5.Open && c5.Close > c5.Open && c5.Open <= p5.Close*1.001 && c5.Close >= p5.Open*0.999 && b5 >= pb5*1.10 && r5 > 0 {
			return PatternEngulfBull
		}
		if r5 > 0 && lw5 >= b5*1.8 && (lw5/r5) >= 0.50 && c5.Close >= c5.Open*0.998 && distSuppPct <= 1.8 {
			return PatternRejectSupp
		}
		if r5 > 0 && uw5 >= b5*2.0 && (uw5/r5) >= 0.55 && (rsi15 >= 70.0 || distResPct <= 1.0) {
			return PatternExhaustion
		}
	}

	return PatternNone
}

func isBullishReversalPattern(pat string) bool {
	return pat == PatternEngulfBull || pat == PatternRejectSupp
}

// AnalyzeChart runs the unified multi-timeframe Chart Analysis Engine on strictly CLOSED candles.
// hasPos & unrealizedPct describe an open position on this token (if any) so the engine also outputs
// live MANTER / VENDER chart decisions.
func AnalyzeChart(
	raw1h, raw15m, raw5m []Candle,
	now int64,
	spreadPct float64,
	spreadKnown bool,
	prof RiskProfile,
	hasPos bool,
	unrealizedPct float64,
	heldSec int64,
) ChartAnalysis {
	c1h := closedCandles(raw1h, 3600, now)
	c15m := closedCandles(raw15m, 900, now)
	c5m := closedCandles(raw5m, 300, now)

	out := ChartAnalysis{
		Trend1h:      TrendFlat,
		Structure15m: TrendFlat,
		Pattern:      PatternNone,
		RSI15m:       50,
		RSI5m:        50,
		VolRatio:     1,
		SpreadPct:    round2(spreadPct),
		SpreadOK:     !spreadKnown || spreadPct <= prof.MaxSpreadPct,
		Verdict:      VerdictWait,
		TrailActPct:  prof.TrailActPct,
		TrailDistPct: prof.TrailDistPct,
		MaxHoldMin:   prof.MaxHoldMin,
	}

	if len(c1h) < 22 || len(c15m) < 25 {
		out.Score = 0
		out.Verdict = VerdictWait
		out.Reason = fmt.Sprintf("Aguardando histórico fechado (1h:%d · 15m:%d)", len(c1h), len(c15m))
		return out
	}

	// Fallback 5m to 15m if 5m feed temporarily missing
	use5m := c5m
	if len(use5m) < 20 {
		use5m = c15m
	}

	last15 := c15m[len(c15m)-1]
	last5 := use5m[len(use5m)-1]
	lastClose := last15.Close
	if last5.Close > 0 {
		lastClose = last5.Close
	}

	// 1. Macro Trend (1h) & Structure (15m)
	trend1h, _, _, _, aligned1h := analyzeTimeframeTrend(c1h)
	struct15m, ema9_15, ema21_15, _, _ := analyzeTimeframeTrend(c15m)
	out.Trend1h = trend1h
	out.Structure15m = struct15m

	// 2. Short-term 5m EMAs
	closes5 := closesOf(use5m)
	e9_5 := calcEMA(closes5, 9)
	e21_5 := calcEMA(closes5, 21)
	ema9_5 := e9_5[len(e9_5)-1]
	ema21_5 := e21_5[len(e21_5)-1]

	// 3. Support & Resistance (1h + 15m)
	support, resistance := detectSupportResistance(c1h, c15m, lastClose)
	out.Support = support
	out.Resistance = resistance
	if lastClose > 0 {
		if support > 0 {
			out.DistSuppPct = round2(math.Max(0, (lastClose-support)/lastClose*100.0))
		}
		if resistance > 0 {
			out.DistResPct = round2(math.Max(0, (resistance-lastClose)/lastClose*100.0))
		}
	}

	// 4. Indicators: RSI(14), ATR(14), Volume Ratio
	closes15 := closesOf(c15m)
	rsi15 := calcRSI(closes15, 14)
	rsi5 := calcRSI(closes5, 14)
	atr15 := calcATR(c15m, 14)
	atr15Pct := 0.0
	if last15.Close > 0 {
		atr15Pct = (atr15 / last15.Close) * 100.0
	}
	volRatio15 := calcVolRatio(c15m, 20)
	out.RSI15m = round2(rsi15)
	out.RSI5m = round2(rsi5)
	out.ATR15mPct = round2(atr15Pct)
	out.VolRatio = round2(volRatio15)

	// 5. ATR stop and take-profit. SUP/RES stay visual and do not size or block the trade.
	slPct := atrStopPct(atr15Pct, prof, false)
	out.SLPct = slPct
	out.TPPct = takeProfitPct(slPct, prof)
	if slPct > 0 {
		out.RRRatio = round2(out.DistResPct / slPct)
	}

	// 6. Candlestick Pattern (15m primary + 5m confirmation)
	pattern := detectCandlePattern(c15m, use5m, support, out.DistSuppPct, out.DistResPct, ema9_15, ema21_15, rsi15, volRatio15)
	out.Pattern = pattern

	// 7. Confluence Score (0..100)
	score := 45

	// Macro 1h trend (-20..+20)
	switch trend1h {
	case TrendUp:
		score += 18
		if aligned1h {
			score += 2
		}
	case TrendDown:
		score -= hourlyDrag(prof, bullishReversalLive(struct15m, momentumBull(last5.Close, last5.Open, ema9_5, ema21_5), rsi15))
	}

	// 15m structure (-14..+14)
	switch struct15m {
	case TrendUp:
		score += 14
	case TrendDown:
		score -= 14
	}

	// 5m momentum (-6..+8)
	if last5.Close > ema9_5 && ema9_5 > ema21_5 && last5.Close > last5.Open {
		score += 8
	} else if last5.Close > ema21_5 {
		score += 3
	} else if last5.Close < ema9_5 && ema9_5 < ema21_5 && last5.Close < last5.Open {
		score -= 6
	}

	// Pattern (-18..+16)
	switch pattern {
	case PatternBreakout:
		score += 16
	case PatternEngulfBull:
		score += 14
	case PatternRejectSupp:
		score += 13
	case PatternPullback:
		score += 12
	case PatternExhaustion:
		score -= 14
	case PatternBreakdown:
		score -= 18
	}

	// RSI(14) 15m (-16..+10)
	bullPat := pattern == PatternBreakout || pattern == PatternEngulfBull || pattern == PatternRejectSupp || pattern == PatternPullback
	if rsi15 > 75.0 {
		score -= 16
	} else if rsi15 > prof.MaxRSI {
		score -= 10
	} else if rsi15 >= 42.0 && rsi15 <= 64.0 {
		score += 8
	} else if rsi15 >= 26.0 && rsi15 < 42.0 && bullPat && out.DistSuppPct <= 2.5 {
		score += 10
	} else if rsi15 < 26.0 && trend1h == TrendDown && !isBullishReversalPattern(pattern) {
		score -= 8
	}

	// Volume confirmation (-6..+10)
	bullBar := last15.Close > last15.Open
	bearBar := last15.Close < last15.Open
	if volRatio15 >= 1.6 && bullBar {
		score += 10
	} else if volRatio15 >= 1.2 && bullBar {
		score += 5
	} else if volRatio15 < 0.55 {
		score -= 5
	} else if volRatio15 >= 1.4 && bearBar {
		score -= 6
	}

	// SUP/RES are a soft quality weight only.
	score -= srSoftPenalty(prof, out.DistResPct, false)
	if out.RRRatio >= 2.0 {
		score += 6
	} else if out.RRRatio >= 1.2 {
		score += 3
	}
	if out.DistSuppPct <= 1.8 && trend1h != TrendDown {
		score += 4
	}

	out.Score = clampInt(score, 0, 100)

	// 8. Chart-Based SELL Logic (evaluated whenever holding an open position)
	if hasPos {
		// Profit-locking exit on exhaustion / resistance rejection
		if unrealizedPct >= 0.8 {
			if pattern == PatternExhaustion ||
				(rsi15 >= 78.0 && bearBar) ||
				(out.DistResPct <= 0.45 && (rsi15 >= 72.0 || pattern == PatternExhaustion)) {
				out.ShouldSell = true
				out.SellReason = SellReasonExhaustion
			}
		}
		// Early loss-cutting / structure-break exit
		if !out.ShouldSell {
			if pattern == PatternBreakdown ||
				(struct15m == TrendDown && trend1h == TrendDown && rsi15 < 44.0 && last5.Close < last5.Open && unrealizedPct <= -0.6) {
				out.ShouldSell = true
				out.SellReason = SellReasonBreakdown
			}
		}
		if !out.ShouldSell && structureFlipAgainstLong(struct15m, momentumBear(last5.Close, last5.Open, ema9_5, ema21_5), rsi15, heldSec) {
			out.ShouldSell = true
			out.SellReason = SellReasonStructureFlipLong
		}
	}

	// 9. Chart-Based BUY Gate
	bearPat := pattern == PatternExhaustion || pattern == PatternBreakdown
	counterTrendOK := prof.AllowCounterTrend &&
		isBullishReversalPattern(pattern) &&
		out.DistSuppPct <= 2.2 &&
		rsi15 <= 38.0 &&
		out.Score >= prof.MinBuyScore+12

	trendAllowsBuy := trend1h != TrendDown || counterTrendOK || reversalClearsHourlyVeto(prof, bullishReversalLive(struct15m, momentumBull(last5.Close, last5.Open, ema9_5, ema21_5), rsi15))
	momBull := momentumBull(last5.Close, last5.Open, ema9_5, ema21_5)
	momBear := momentumBear(last5.Close, last5.Open, ema9_5, ema21_5)

	spotChase := longChaseReason(prof, rsi15, lastClose, ema21_15, atr15)
	if pattern == PatternBreakout && rsi15 < longRSIChase(prof) && volRatio15 >= breakoutVolumeFloor(prof) {
		spotChase = ""
	}
	spotLiq := liquidityBlockReason(prof, spreadPct, spreadKnown, volRatio15, now, false)
	if !hasPos &&
		out.SpreadOK &&
		spotChase == "" &&
		spotLiq == "" &&
		out.Score >= prof.MinBuyScore &&
		rsi15 <= prof.MaxRSI &&
		!bearPat &&
		trendAllowsBuy &&
		profileConfirmsLong(prof, trend1h, struct15m, momBull, momBear) {
		out.ShouldBuy = true
	}

	// 10. Verdict + concise plain-Portuguese Reason
	if hasPos {
		if out.ShouldSell {
			out.Verdict = VerdictSell
			if out.SellReason == SellReasonStructureFlipLong {
				out.Reason = SellReasonStructureFlipLong
			} else if out.SellReason == SellReasonExhaustion {
				out.Reason = fmt.Sprintf("%s perto da resistência · RSI %.0f · travando lucro", patternOrDefault(pattern, "Exaustão"), rsi15)
			} else {
				out.Reason = fmt.Sprintf("Perda de estrutura (1h %s · 15m %s) · vol %.1fx · protegendo saldo", trend1h, struct15m, volRatio15)
			}
		} else {
			out.Verdict = VerdictHold
			out.Reason = fmt.Sprintf("Mantendo posição · 1h %s · 15m %s · RSI %.0f · nota %d/100", trend1h, struct15m, rsi15, out.Score)
		}
		return out
	}

	if out.ShouldBuy {
		out.Verdict = VerdictBuy
		patLabel := pattern
		if patLabel == PatternNone {
			patLabel = "Força compradora"
		}
		out.Reason = fmt.Sprintf("%s no 1h + %s · RSI %.0f · vol %.1fx · R:R %.2fx", trend1h, patLabel, rsi15, volRatio15, out.RRRatio)
		return out
	}

	// Explain why not buying
	if !out.SpreadOK {
		out.Verdict = VerdictAvoid
		out.Reason = fmt.Sprintf("Spread %.2f%% acima do limite (%.2f%%)", spreadPct, prof.MaxSpreadPct)
		return out
	}
	if pattern == PatternBreakdown {
		out.Verdict = VerdictAvoid
		out.Reason = fmt.Sprintf("Perda de estrutura abaixo do suporte · vol %.1fx — evitando compra", volRatio15)
		return out
	}
	if trend1h == TrendDown {
		out.Verdict = VerdictAvoid
		out.Reason = fmt.Sprintf("Tendência de baixa no 1h (nota %d/100) — aguardando reversão no suporte", out.Score)
		return out
	}
	if spotLiq != "" {
		out.Verdict = VerdictAvoid
		out.Reason = spotLiq
		return out
	}
	if spotChase != "" {
		out.Verdict = VerdictWait
		out.Reason = spotChase
		return out
	}
	if rsi15 > prof.MaxRSI {
		out.Verdict = VerdictWait
		out.Reason = fmt.Sprintf("RSI %.0f esticado (máx %.0f) — aguardando recuo", rsi15, prof.MaxRSI)
		return out
	}
	if pattern == PatternExhaustion {
		out.Verdict = VerdictAvoid
		out.Reason = fmt.Sprintf("Exaustão no topo (RSI %.0f) — evitando compra no topo", rsi15)
		return out
	}
	if out.Score <= 35 {
		out.Verdict = VerdictAvoid
		out.Reason = fmt.Sprintf("Gráfico fraco (%d/100 · 1h %s · 15m %s) — evitando entrada", out.Score, trend1h, struct15m)
		return out
	}
	out.Verdict = VerdictWait
	out.Reason = fmt.Sprintf("%s no 1h · 15m %s · nota %d/100 (mín. %d) — aguardando gatilho", trend1h, struct15m, out.Score, prof.MinBuyScore)
	return out
}

func patternOrDefault(p, fallback string) string {
	if p == "" || p == PatternNone {
		return fallback
	}
	return p
}
