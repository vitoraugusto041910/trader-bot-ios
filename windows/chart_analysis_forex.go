package main

import (
	"fmt"
	"math"
)

const (
	VerdictShort = "SHORT"
	VerdictClose = "FECHAR"

	PatternEngulfBear    = "Engolfo de baixa"
	PatternRejectRes     = "Rejeição na resistência"
	PatternPullbackBear  = "Pullback na EMA21 (baixa)"
	PatternExhaustionLow = "Exaustão no fundo"

	SellReasonBottomExhaustion = "FECHAR SHORT (exaustão no fundo)"
	SellReasonBullBreakout     = "FECHAR SHORT (rompimento de alta)"
)

// analyzeForexTimeframeTrend returns trend + alignedBull + alignedBear for gold/Forex timeframes.
func analyzeForexTimeframeTrend(candles []Candle) (trend string, ema9Last, ema21Last, ema50Last float64, alignedBull, alignedBear bool) {
	n := len(candles)
	if n < 10 {
		return TrendFlat, 0, 0, 0, false, false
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
	if slope21Pct > 0.05 {
		bullPts++
	} else if slope21Pct < -0.05 {
		bearPts++
	}
	if sw == TrendUp {
		bullPts++
	} else if sw == TrendDown {
		bearPts++
	}

	alignedBull = lastClose > ema9Last && ema9Last > ema21Last && ema21Last > ema50Last
	alignedBear = lastClose < ema9Last && ema9Last < ema21Last && ema21Last < ema50Last
	if bullPts >= 3 && bearPts <= 1 {
		return TrendUp, ema9Last, ema21Last, ema50Last, alignedBull, false
	}
	if bearPts >= 3 && bullPts <= 1 {
		return TrendDown, ema9Last, ema21Last, ema50Last, false, alignedBear
	}
	return TrendFlat, ema9Last, ema21Last, ema50Last, false, false
}

// detectForexSupportResistance uses gold-calibrated clustering (0.2%) so S/R lines reflect real XAUUSD zones.
func detectForexSupportResistance(c1h, c15m []Candle, lastClose float64) (support, resistance float64) {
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

	suppClusters := clusterLevels(suppRaw, 0.002)
	resClusters := clusterLevels(resRaw, 0.002)

	// Prefer major 1h support below lastClose*0.998; else nearest 15m support below lastClose*0.997
	bestSupp := 0.0
	for _, lv := range suppClusters {
		if lv.weight >= 2.0 && lv.price <= lastClose*0.998 && lv.price > bestSupp {
			bestSupp = lv.price
		}
	}
	if bestSupp <= 0 {
		for _, lv := range suppClusters {
			if lv.price <= lastClose*0.997 && lv.price > bestSupp {
				bestSupp = lv.price
			}
		}
	}

	// Prefer major 1h resistance above lastClose*1.002; else nearest 15m resistance above lastClose*1.003
	bestRes := 0.0
	for _, lv := range resClusters {
		if lv.weight >= 2.0 && lv.price >= lastClose*1.002 && (bestRes == 0 || lv.price < bestRes) {
			bestRes = lv.price
		}
	}
	if bestRes <= 0 {
		for _, lv := range resClusters {
			if lv.price >= lastClose*1.003 && (bestRes == 0 || lv.price < bestRes) {
				bestRes = lv.price
			}
		}
	}

	look := 24
	if len(c15m) < look {
		look = len(c15m)
	}
	if look > 0 {
		lo := c15m[len(c15m)-look].Low
		hi := c15m[len(c15m)-look].High
		for i := len(c15m) - look; i < len(c15m); i++ {
			if c15m[i].Low < lo {
				lo = c15m[i].Low
			}
			if c15m[i].High > hi {
				hi = c15m[i].High
			}
		}
		if bestSupp <= 0 {
			if lo < lastClose*0.994 {
				bestSupp = lo
			} else {
				bestSupp = lastClose * 0.985
			}
		}
		if bestRes <= 0 {
			if hi > lastClose*1.006 {
				bestRes = hi
			} else {
				bestRes = lastClose * 1.015
			}
		}
	}
	return round2(bestSupp), round2(bestRes)
}

func detectForexCandlePattern(c15m, c5m []Candle, support, resistance, distSuppPct, distResPct, ema9_15, ema21_15, rsi15, volRatio15 float64) string {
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

	// 1. Breakdown below support / structure loss with volume
	if c.Close < c.Open && rng > 0 {
		belowSupp := support > 0 && c.Close < support*0.999 && volRatio15 >= 1.15
		belowLo10 := c.Close < lo10*0.9995 && (body/rng) >= 0.45 && volRatio15 >= 1.10
		if belowSupp || belowLo10 {
			return PatternBreakdown
		}
	}

	// 2. Bullish Breakout above recent highs with volume
	if c.Close > hi12 && c.Close > c.Open && rng > 0 && (body/rng) >= 0.45 && volRatio15 >= 1.25 {
		return PatternBreakout
	}

	// 3. Bearish Engulfing
	if p.Close > p.Open && c.Close < c.Open && c.Open >= p.Close*0.9995 && c.Close <= p.Open*1.0005 && body >= pBody*1.05 && rng > 0 {
		return PatternEngulfBear
	}

	// 4. Bullish Engulfing
	if p.Close < p.Open && c.Close > c.Open && c.Open <= p.Close*1.0005 && c.Close >= p.Open*0.9995 && body >= pBody*1.05 && rng > 0 {
		return PatternEngulfBull
	}

	// 5. Upper-wick Rejection at resistance / Top exhaustion
	if rng > 0 && upperWick >= body*1.6 && (upperWick/rng) >= 0.45 && (distResPct <= 0.8 || rsi15 >= 68.0) {
		if rsi15 >= 70.0 {
			return PatternExhaustion
		}
		return PatternRejectRes
	}

	// 6. Lower-wick Rejection at support / Bottom exhaustion
	if rng > 0 && lowerWick >= body*1.6 && (lowerWick/rng) >= 0.45 && (distSuppPct <= 0.8 || rsi15 <= 32.0) {
		if rsi15 <= 30.0 {
			return PatternExhaustionLow
		}
		return PatternRejectSupp
	}

	// 7. Bullish pullback bounce on EMA21
	if ema21_15 > 0 && c.Low <= ema21_15*1.0015 && c.Close > ema21_15 && c.Close > c.Open && ema9_15 >= ema21_15*0.999 {
		return PatternPullback
	}

	// 8. Bearish pullback rejection on EMA21
	if ema21_15 > 0 && c.High >= ema21_15*0.9985 && c.Close < ema21_15 && c.Close < c.Open && ema9_15 <= ema21_15*1.001 {
		return PatternPullbackBear
	}

	// 9. Secondary 5m confirmation
	n5 := len(c5m)
	if n5 >= 4 {
		c5 := c5m[n5-1]
		p5 := c5m[n5-2]
		r5 := c5.High - c5.Low
		b5 := math.Abs(c5.Close - c5.Open)
		pb5 := math.Abs(p5.Close - p5.Open)
		if p5.Close < p5.Open && c5.Close > c5.Open && b5 >= pb5*1.10 && r5 > 0 {
			return PatternEngulfBull
		}
		if p5.Close > p5.Open && c5.Close < c5.Open && b5 >= pb5*1.10 && r5 > 0 {
			return PatternEngulfBear
		}
	}

	return PatternNone
}

func isForexBullPattern(pat string) bool {
	return pat == PatternBreakout || pat == PatternEngulfBull || pat == PatternRejectSupp || pat == PatternPullback || pat == PatternExhaustionLow
}

func isForexBearPattern(pat string) bool {
	return pat == PatternBreakdown || pat == PatternEngulfBear || pat == PatternRejectRes || pat == PatternPullbackBear || pat == PatternExhaustion
}

// AnalyzeForexChart runs the bidirectional (LONG + SHORT) Chart Analysis Engine on CLOSED candles for XAUUSD.
// posSide: "", "LONG", or "SHORT".
func AnalyzeForexChart(
	raw1h, raw15m, raw5m []Candle,
	now int64,
	spreadPct float64,
	spreadKnown bool,
	prof RiskProfile,
	posSide string,
	unrealizedPct float64,
	forexClosed bool,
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
		SpreadOK:     !spreadKnown || spreadPct < xauMaxSpreadPct,
		Verdict:      VerdictWait,
		TrailActPct:  prof.ForexTrailActPct,
		TrailDistPct: prof.ForexTrailDistPct,
		MaxHoldMin:   prof.MaxHoldMin,
		ForexClosed:  forexClosed,
	}

	if len(c1h) < 22 || len(c15m) < 25 {
		out.Score = 0
		out.Verdict = VerdictWait
		out.Reason = fmt.Sprintf("Aguardando histórico fechado de XAUUSD (1h:%d · 15m:%d)", len(c1h), len(c15m))
		return out
	}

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

	trend1h, _, _, _, alignedBull1h, alignedBear1h := analyzeForexTimeframeTrend(c1h)
	struct15m, ema9_15, ema21_15, _, _, _ := analyzeForexTimeframeTrend(c15m)
	out.Trend1h = trend1h
	out.Structure15m = struct15m

	closes5 := closesOf(use5m)
	e9_5 := calcEMA(closes5, 9)
	e21_5 := calcEMA(closes5, 21)
	ema9_5 := e9_5[len(e9_5)-1]
	ema21_5 := e21_5[len(e21_5)-1]

	support, resistance := detectForexSupportResistance(c1h, c15m, lastClose)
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

	pattern := detectForexCandlePattern(c15m, use5m, support, resistance, out.DistSuppPct, out.DistResPct, ema9_15, ema21_15, rsi15, volRatio15)
	out.Pattern = pattern

	// Intraday swing stops behind recent 5m/15m structure, clamped to 0.9x–1.8x ATR.
	longSL := intradayStopPct(SideLong, lastClose, atr15, use5m, c15m)
	shortSL := intradayStopPct(SideShort, lastClose, atr15, use5m, c15m)
	if longSL <= 0 {
		longSL = atrStopPct(atr15Pct, prof, true)
	}
	if shortSL <= 0 {
		shortSL = longSL
	}

	longRR := 0.0
	if longSL > 0 {
		longRR = round2(out.DistResPct / longSL)
	}
	shortRR := 0.0
	if shortSL > 0 {
		shortRR = round2(out.DistSuppPct / shortSL)
	}

	// Weekend Forex market closure: display chart & S/R cleanly, never fire entries
	if forexClosed {
		out.Score = 0
		out.SLPct = longSL
		out.RRRatio = longRR
		out.Verdict = VerdictWait
		out.Reason = "Mercado Forex fechado (fim de semana) — exibindo último gráfico"
		return out
	}

	bullBar := last15.Close > last15.Open
	bearBar := last15.Close < last15.Open
	bullPat := isForexBullPattern(pattern)
	bearPat := isForexBearPattern(pattern)

	// --- LONG Confluence Score (0..100) ---
	longScore := 45
	switch trend1h {
	case TrendUp:
		longScore += 18
		if alignedBull1h {
			longScore += 2
		}
	case TrendDown:
		longScore -= hourlyDrag(prof, bullishReversalLive(struct15m, momentumBull(last5.Close, last5.Open, ema9_5, ema21_5), rsi15))
	}
	switch struct15m {
	case TrendUp:
		longScore += 14
	case TrendDown:
		longScore -= 14
	}
	if last5.Close > ema9_5 && ema9_5 > ema21_5 && last5.Close > last5.Open {
		longScore += 8
	} else if last5.Close > ema21_5 {
		longScore += 3
	} else if last5.Close < ema9_5 && ema9_5 < ema21_5 && last5.Close < last5.Open {
		longScore -= 6
	}
	switch pattern {
	case PatternBreakout:
		longScore += 16
	case PatternEngulfBull:
		longScore += 14
	case PatternRejectSupp, PatternExhaustionLow:
		longScore += 13
	case PatternPullback:
		longScore += 12
	case PatternExhaustion, PatternRejectRes:
		longScore -= 14
	case PatternBreakdown, PatternEngulfBear:
		longScore -= 18
	case PatternPullbackBear:
		longScore -= 12
	}
	if rsi15 > 75.0 {
		longScore -= 16
	} else if rsi15 > prof.MaxRSI {
		longScore -= 10
	} else if rsi15 >= 42.0 && rsi15 <= 64.0 {
		longScore += 8
	} else if rsi15 >= 26.0 && rsi15 < 42.0 && bullPat && out.DistSuppPct <= 1.0 {
		longScore += 10
	}
	if volRatio15 >= 1.6 && bullBar {
		longScore += 10
	} else if volRatio15 >= 1.2 && bullBar {
		longScore += 5
	} else if volRatio15 < 0.55 {
		longScore -= 5
	} else if volRatio15 >= 1.4 && bearBar {
		longScore -= 6
	}
	longScore -= srSoftPenalty(prof, out.DistResPct, true)
	if longRR >= 2.0 {
		longScore += 6
	} else if longRR >= 1.2 {
		longScore += 3
	}
	if out.DistSuppPct <= 0.75 && trend1h != TrendDown {
		longScore += 4
	}
	vwap := calcVWAP(c15m)
	setupLabel := ""
	if ok, label, boost := pullbackLongSetup(struct15m, lastClose, ema9_15, ema21_15, vwap, rsi15, atr15, momentumBull(last5.Close, last5.Open, ema9_5, ema21_5), last5); ok {
		longScore += boost
		setupLabel = label
	} else if earlyBreakoutLong(prof, use5m, c15m, rsi15, volRatio15) {
		longScore += 10
		setupLabel = "Rompimento c/ Volume"
	}
	longScore = clampInt(longScore, 0, 100)

	// --- SHORT Confluence Score (0..100) ---
	shortScore := 45
	switch trend1h {
	case TrendDown:
		shortScore += 18
		if alignedBear1h {
			shortScore += 2
		}
	case TrendUp:
		shortScore -= hourlyDrag(prof, bearishReversalLive(struct15m, momentumBear(last5.Close, last5.Open, ema9_5, ema21_5), rsi15))
	}
	switch struct15m {
	case TrendDown:
		shortScore += 14
	case TrendUp:
		shortScore -= 14
	}
	if last5.Close < ema9_5 && ema9_5 < ema21_5 && last5.Close < last5.Open {
		shortScore += 8
	} else if last5.Close < ema21_5 {
		shortScore += 3
	} else if last5.Close > ema9_5 && ema9_5 > ema21_5 && last5.Close > last5.Open {
		shortScore -= 6
	}
	switch pattern {
	case PatternBreakdown:
		shortScore += 16
	case PatternEngulfBear:
		shortScore += 14
	case PatternRejectRes, PatternExhaustion:
		shortScore += 13
	case PatternPullbackBear:
		shortScore += 12
	case PatternExhaustionLow, PatternRejectSupp:
		shortScore -= 14
	case PatternBreakout, PatternEngulfBull:
		shortScore -= 18
	case PatternPullback:
		shortScore -= 12
	}
	if rsi15 < 25.0 {
		shortScore -= 16
	} else if rsi15 < prof.MinShortRSI {
		shortScore -= 10
	} else if rsi15 >= 36.0 && rsi15 <= 58.0 {
		shortScore += 8
	} else if rsi15 > 58.0 && rsi15 <= 74.0 && bearPat && out.DistResPct <= 1.0 {
		shortScore += 10
	}
	if volRatio15 >= 1.6 && bearBar {
		shortScore += 10
	} else if volRatio15 >= 1.2 && bearBar {
		shortScore += 5
	} else if volRatio15 < 0.55 {
		shortScore -= 5
	} else if volRatio15 >= 1.4 && bullBar {
		shortScore -= 6
	}
	shortScore -= srSoftPenalty(prof, out.DistSuppPct, true)
	if shortRR >= 2.0 {
		shortScore += 6
	} else if shortRR >= 1.2 {
		shortScore += 3
	}
	if out.DistResPct <= 0.75 && trend1h != TrendUp {
		shortScore += 4
	}
	shortSetup := ""
	if ok, label, boost := pullbackShortSetup(struct15m, lastClose, ema9_15, ema21_15, vwap, rsi15, atr15, momentumBear(last5.Close, last5.Open, ema9_5, ema21_5), last5); ok {
		shortScore += boost
		shortSetup = label
	} else if earlyBreakoutShort(prof, use5m, c15m, rsi15, volRatio15) {
		shortScore += 10
		shortSetup = "Rompimento c/ Volume"
	}
	shortScore = clampInt(shortScore, 0, 100)
	out.ShortScore = shortScore

	// --- Position Management (LONG or SHORT open) ---
	if posSide == SideLong {
		out.Direction = SideLong
		out.Score = longScore
		out.SLPct = longSL
		out.TPPct = takeProfitPct(longSL, prof)
		out.RRRatio = longRR

		if structureFlipAgainstLong(struct15m, momentumBear(last5.Close, last5.Open, ema9_5, ema21_5), rsi15, heldSec) {
			out.ShouldSell = true
			out.SellReason = SellReasonStructureFlipLong
		}
		if !out.ShouldSell && unrealizedPct >= 1.5 {
			if pattern == PatternExhaustion || pattern == PatternRejectRes ||
				(rsi15 >= 78.0 && bearBar) ||
				(out.DistResPct <= 0.25 && (rsi15 >= 70.0 || bearPat)) {
				out.ShouldSell = true
				out.SellReason = SellReasonExhaustion
			}
		}
		if !out.ShouldSell {
			if pattern == PatternBreakdown ||
				(struct15m == TrendDown && trend1h == TrendDown && rsi15 < 44.0 && last5.Close < last5.Open && unrealizedPct <= -1.0) {
				out.ShouldSell = true
				out.SellReason = SellReasonBreakdown
			}
		}
		if out.ShouldSell {
			out.Verdict = VerdictSell
			if out.SellReason == SellReasonStructureFlipLong {
				out.Reason = SellReasonStructureFlipLong
			} else {
				out.Reason = fmt.Sprintf("%s · 1h %s · RSI %.0f · encerrando LONG", out.SellReason, trend1h, rsi15)
			}
		} else {
			out.Verdict = VerdictHold
			out.Reason = fmt.Sprintf("Mantendo LONG · 1h %s · 15m %s · RSI %.0f · nota %d/100", trend1h, struct15m, rsi15, out.Score)
		}
		return out
	}

	if posSide == SideShort {
		out.Direction = SideShort
		out.Score = shortScore
		out.SLPct = shortSL
		out.TPPct = takeProfitPct(shortSL, prof)
		out.RRRatio = shortRR

		if structureFlipAgainstShort(struct15m, momentumBull(last5.Close, last5.Open, ema9_5, ema21_5), rsi15, heldSec) {
			out.ShouldSell = true
			out.SellReason = SellReasonStructureFlipShort
		}
		if !out.ShouldSell && unrealizedPct >= 1.5 {
			if pattern == PatternExhaustionLow || pattern == PatternRejectSupp ||
				(rsi15 <= 24.0 && bullBar) ||
				(out.DistSuppPct <= 0.25 && (rsi15 <= 30.0 || bullPat)) {
				out.ShouldSell = true
				out.SellReason = SellReasonBottomExhaustion
			}
		}
		if !out.ShouldSell {
			if pattern == PatternBreakout ||
				(pattern == PatternEngulfBull && trend1h == TrendUp) ||
				(struct15m == TrendUp && trend1h == TrendUp && rsi15 > 56.0 && last5.Close > last5.Open && unrealizedPct <= -1.0) {
				out.ShouldSell = true
				out.SellReason = SellReasonBullBreakout
			}
		}
		if out.ShouldSell {
			out.Verdict = VerdictClose
			if out.SellReason == SellReasonStructureFlipShort {
				out.Reason = SellReasonStructureFlipShort
			} else {
				out.Reason = fmt.Sprintf("%s · 1h %s · RSI %.0f · encerrando SHORT", out.SellReason, trend1h, rsi15)
			}
		} else {
			out.Verdict = VerdictHold
			out.Reason = fmt.Sprintf("Mantendo SHORT · 1h %s · 15m %s · RSI %.0f · nota %d/100", trend1h, struct15m, rsi15, out.Score)
		}
		return out
	}

	// --- Entry Gates (No open position) ---
	counterLongOK := prof.AllowCounterTrend &&
		(pattern == PatternEngulfBull || pattern == PatternRejectSupp || pattern == PatternExhaustionLow) &&
		out.DistSuppPct <= 0.9 && rsi15 <= 36.0 && longScore >= prof.MinBuyScore+12
	momBull := momentumBull(last5.Close, last5.Open, ema9_5, ema21_5)
	momBear := momentumBear(last5.Close, last5.Open, ema9_5, ema21_5)
	liqBlock := liquidityBlockReason(prof, spreadPct, spreadKnown, volRatio15, now, true)
	longChase := longChaseReason(prof, rsi15, lastClose, ema21_15, atr15)
	shortChase := shortChaseReason(prof, rsi15, lastClose, ema21_15, atr15)
	if setupLabel == "Rompimento c/ Volume" && rsi15 < longRSIChase(prof) {
		longChase = ""
	}
	if shortSetup == "Rompimento c/ Volume" && rsi15 > shortRSIChase(prof) {
		shortChase = ""
	}
	canBuy := out.SpreadOK && liqBlock == "" && longChase == "" &&
		longScore >= prof.MinBuyScore &&
		rsi15 <= prof.MaxRSI &&
		!bearPat &&
		(trend1h != TrendDown || counterLongOK || reversalClearsHourlyVeto(prof, bullishReversalLive(struct15m, momBull, rsi15))) &&
		profileConfirmsLong(prof, trend1h, struct15m, momBull, momBear)

	counterShortOK := prof.AllowCounterTrend &&
		(pattern == PatternEngulfBear || pattern == PatternRejectRes || pattern == PatternExhaustion) &&
		out.DistResPct <= 0.9 && rsi15 >= 64.0 && shortScore >= prof.MinBuyScore+12
	canShort := out.SpreadOK && liqBlock == "" && shortChase == "" &&
		shortScore >= prof.MinBuyScore &&
		rsi15 >= prof.MinShortRSI &&
		!bullPat &&
		(trend1h != TrendUp || counterShortOK || reversalClearsHourlyVeto(prof, bearishReversalLive(struct15m, momBear, rsi15))) &&
		profileConfirmsShort(prof, trend1h, struct15m, momBull, momBear)

	if canBuy && (!canShort || longScore >= shortScore) {
		out.ShouldBuy = true
		out.Direction = SideLong
		out.Score = longScore
		out.SLPct = longSL
		out.TPPct = takeProfitPct(longSL, prof)
		out.RRRatio = longRR
		out.Verdict = VerdictBuy
		label := patternOrDefault(pattern, "Força compradora")
		if setupLabel != "" {
			label = setupLabel
		}
		out.Reason = fmt.Sprintf("LONG · %s · %s no 1h · RSI %.0f · vol %.1fx · R:R %.2fx", label, trend1h, rsi15, volRatio15, longRR)
		return out
	}

	if canShort {
		out.ShouldShort = true
		out.Direction = SideShort
		out.Score = shortScore
		out.SLPct = shortSL
		out.TPPct = takeProfitPct(shortSL, prof)
		out.RRRatio = shortRR
		out.Verdict = VerdictShort
		label := patternOrDefault(pattern, "Força vendedora")
		if shortSetup != "" {
			label = shortSetup
		}
		out.Reason = fmt.Sprintf("SHORT · %s · %s no 1h · RSI %.0f · vol %.1fx · R:R %.2fx", label, trend1h, rsi15, volRatio15, shortRR)
		return out
	}

	// Neither side triggered: report the dominant side cleanly
	preferShort := shortScore > longScore || (shortScore == longScore && trend1h == TrendDown)
	if preferShort {
		out.Direction = SideShort
		out.Score = shortScore
		out.SLPct = shortSL
		out.TPPct = takeProfitPct(shortSL, prof)
		out.RRRatio = shortRR
	} else {
		out.Direction = SideLong
		out.Score = longScore
		out.SLPct = longSL
		out.TPPct = takeProfitPct(longSL, prof)
		out.RRRatio = longRR
	}

	if liqBlock != "" {
		out.Verdict = VerdictAvoid
		out.Reason = liqBlock
		return out
	}
	if !preferShort && longChase != "" {
		out.Verdict = VerdictWait
		out.Reason = longChase
		return out
	}
	if preferShort && shortChase != "" {
		out.Verdict = VerdictWait
		out.Reason = shortChase
		return out
	}
	if preferShort {
		if rsi15 < prof.MinShortRSI {
			out.Verdict = VerdictWait
			out.Reason = fmt.Sprintf("RSI %.0f sobrevendido (mín. %.0f p/ SHORT) — aguardando repique", rsi15, prof.MinShortRSI)
			return out
		}
		if bullPat {
			out.Verdict = VerdictWait
			out.Reason = fmt.Sprintf("Viés SHORT (%d/100), mas padrão %s no curto prazo — aguardando confirmação", out.Score, pattern)
			return out
		}
		if out.Score <= 35 {
			out.Verdict = VerdictAvoid
			out.Reason = fmt.Sprintf("Gráfico indefinido (%d/100 · 1h %s · 15m %s) — aguardando direção", out.Score, trend1h, struct15m)
			return out
		}
		out.Verdict = VerdictWait
		out.Reason = fmt.Sprintf("Viés SHORT · 1h %s · 15m %s · nota %d/100 (mín. %d) — aguardando gatilho", trend1h, struct15m, out.Score, prof.MinBuyScore)
		return out
	}

	if rsi15 > prof.MaxRSI {
		out.Verdict = VerdictWait
		out.Reason = fmt.Sprintf("RSI %.0f esticado (máx %.0f p/ LONG) — aguardando recuo", rsi15, prof.MaxRSI)
		return out
	}
	if bearPat {
		out.Verdict = VerdictWait
		out.Reason = fmt.Sprintf("Viés LONG (%d/100), mas padrão %s no curto prazo — aguardando confirmação", out.Score, pattern)
		return out
	}
	if out.Score <= 35 {
		out.Verdict = VerdictAvoid
		out.Reason = fmt.Sprintf("Gráfico indefinido (%d/100 · 1h %s · 15m %s) — aguardando direção", out.Score, trend1h, struct15m)
		return out
	}
	out.Verdict = VerdictWait
	out.Reason = fmt.Sprintf("Viés LONG · 1h %s · 15m %s · nota %d/100 (mín. %d) — aguardando gatilho", trend1h, struct15m, out.Score, prof.MinBuyScore)
	return out
}
