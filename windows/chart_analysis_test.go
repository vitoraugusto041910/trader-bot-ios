package main

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func genTrendCandles(n int, startTS, stepSec int64, startPx, driftPerBar, waveAmp, vol float64) []Candle {
	out := make([]Candle, n)
	px := startPx
	for i := 0; i < n; i++ {
		wave := math.Sin(float64(i)*0.75) * waveAmp * px
		open := px
		closePx := px*(1.0+driftPerBar) + wave*0.25
		if closePx <= 0.0001 {
			closePx = 0.0001
		}
		hi := math.Max(open, closePx) * (1.0 + 0.004)
		lo := math.Min(open, closePx) * (1.0 - 0.004)
		out[i] = Candle{
			TS:     startTS + int64(i)*stepSec,
			Open:   open,
			High:   hi,
			Low:    lo,
			Close:  closePx,
			Volume: vol,
		}
		px = closePx
	}
	return out
}

func TestClosedCandlesDropsFormingBar(t *testing.T) {
	now := int64(1700000000)
	c := []Candle{
		{TS: now - 1800, Close: 1.0},
		{TS: now - 900, Close: 1.05},
		{TS: now - 300, Close: 1.20}, // still forming for 15m (step 900)
	}
	closed := closedCandles(c, 900, now)
	if len(closed) != 2 {
		t.Fatalf("expected 2 closed 15m candles, got %d", len(closed))
	}
	if closed[len(closed)-1].Close != 1.05 {
		t.Fatalf("unexpected last closed close: %v", closed[len(closed)-1].Close)
	}
}

func TestAnalyzeTimeframeTrendRegimes(t *testing.T) {
	now := int64(1700000000)
	up := genTrendCandles(60, now-60*3600, 3600, 1.0, 0.008, 0.015, 1000)
	dn := genTrendCandles(60, now-60*3600, 3600, 2.0, -0.008, 0.015, 1000)
	flat := genTrendCandles(60, now-60*3600, 3600, 1.0, 0.0, 0.012, 1000)

	trUp, _, _, _, _ := analyzeTimeframeTrend(up)
	trDn, _, _, _, _ := analyzeTimeframeTrend(dn)
	trFlat, _, _, _, _ := analyzeTimeframeTrend(flat)

	if trUp != TrendUp {
		t.Fatalf("expected Uptrend=%s, got %s", TrendUp, trUp)
	}
	if trDn != TrendDown {
		t.Fatalf("expected Downtrend=%s, got %s", TrendDown, trDn)
	}
	if trFlat != TrendFlat {
		t.Fatalf("expected Flat=%s, got %s", TrendFlat, trFlat)
	}
}

func TestSupportResistanceAndRRGate(t *testing.T) {
	now := int64(1700000000)
	// Build oscillating candles between support ~1.00 and resistance ~1.10
	c1h := make([]Candle, 50)
	for i := 0; i < 50; i++ {
		mid := 1.05 + 0.045*math.Sin(float64(i)*0.9)
		c1h[i] = Candle{
			TS:     now - int64(50-i)*3600,
			Open:   mid - 0.003,
			High:   mid + 0.006,
			Low:    mid - 0.006,
			Close:  mid + 0.003,
			Volume: 1000,
		}
	}
	c15 := make([]Candle, 50)
	for i := 0; i < 50; i++ {
		mid := 1.05 + 0.045*math.Sin(float64(i)*0.9)
		c15[i] = Candle{
			TS:     now - int64(50-i)*900,
			Open:   mid - 0.002,
			High:   mid + 0.005,
			Low:    mid - 0.005,
			Close:  mid + 0.002,
			Volume: 500,
		}
	}
	// Place last close right below resistance (~1.094)
	c15[49].Open = 1.090
	c15[49].Close = 1.094
	c15[49].High = 1.096
	c15[49].Low = 1.089

	supp, res := detectSupportResistance(c1h, c15, 1.094)
	if supp <= 0.95 || supp >= 1.095 {
		t.Fatalf("unexpected support: %v", supp)
	}
	if res <= 1.094 {
		t.Fatalf("expected resistance above 1.094, got %v", res)
	}

	// SUP/RES stay visible, but they no longer hard-block the entry or the reason text.
	an := AnalyzeChart(c1h, c15, c15, now, 0.15, true, profileFor(ProfileMedium), false, 0, 0)
	if strings.Contains(an.Reason, "Perto da resistência") || strings.Contains(an.Reason, "1.05x") {
		t.Fatalf("Mediano não deve bloquear pela linha RES, reason=%s", an.Reason)
	}
	agg := AnalyzeChart(c1h, c15, c15, now, 0.15, true, profileFor(ProfileAggressive), false, 0, 0)
	if strings.Contains(agg.Reason, "Perto da resistência") || strings.Contains(agg.Reason, "0.85x") {
		t.Fatalf("Arriscado não deve bloquear pela linha RES, reason=%s", agg.Reason)
	}
	if an.Support <= 0 || an.Resistance <= 0 {
		t.Fatalf("SUP/RES devem continuar no gráfico: supp=%v res=%v", an.Support, an.Resistance)
	}
}

func TestCandlestickPatternsDetection(t *testing.T) {
	now := int64(1700000000)
	base := func() []Candle {
		c := genTrendCandles(35, now-35*900, 900, 1.0, 0.001, 0.005, 1000)
		return c
	}

	// 1. Breakout with volume
	cBrk := base()
	n := len(cBrk)
	maxHi := 0.0
	for i := n - 13; i < n-1; i++ {
		if cBrk[i].High > maxHi {
			maxHi = cBrk[i].High
		}
	}
	cBrk[n-1] = Candle{TS: cBrk[n-1].TS, Open: maxHi * 0.995, High: maxHi * 1.022, Low: maxHi * 0.994, Close: maxHi * 1.018, Volume: 2200}
	pat := detectCandlePattern(cBrk, cBrk, 0.95, 5.0, 5.0, 1.01, 1.00, 58, 2.2)
	if pat != PatternBreakout {
		t.Fatalf("expected %s, got %s", PatternBreakout, pat)
	}

	// 2. Bullish Engulfing
	cEng := base()
	cEng[n-2] = Candle{TS: cEng[n-2].TS, Open: 1.020, High: 1.022, Low: 1.008, Close: 1.010, Volume: 1000}
	cEng[n-1] = Candle{TS: cEng[n-1].TS, Open: 1.009, High: 1.026, Low: 1.008, Close: 1.024, Volume: 1100}
	pat = detectCandlePattern(cEng, cEng, 1.00, 2.0, 4.0, 1.01, 1.00, 50, 1.1)
	if pat != PatternEngulfBull {
		t.Fatalf("expected %s, got %s", PatternEngulfBull, pat)
	}

	// 3. Hammer / Rejection at support
	cHam := base()
	cHam[n-1] = Candle{TS: cHam[n-1].TS, Open: 1.006, High: 1.009, Low: 0.986, Close: 1.007, Volume: 1100}
	pat = detectCandlePattern(cHam, cHam, 0.995, 1.2, 5.0, 1.00, 1.00, 42, 1.1)
	if pat != PatternRejectSupp {
		t.Fatalf("expected %s, got %s", PatternRejectSupp, pat)
	}

	// 4. Pullback on EMA21
	cPb := base()
	cPb[n-2] = Candle{TS: cPb[n-2].TS, Open: 1.005, High: 1.010, Low: 1.003, Close: 1.008, Volume: 900}
	cPb[n-1] = Candle{TS: cPb[n-1].TS, Open: 1.004, High: 1.014, Low: 1.001, Close: 1.012, Volume: 1050}
	pat = detectCandlePattern(cPb, cPb, 0.97, 4.0, 5.0, 1.008, 1.003, 52, 1.05)
	if pat != PatternPullback {
		t.Fatalf("expected %s, got %s", PatternPullback, pat)
	}

	// 5. Exhaustion at top (upper wick near resistance)
	cExh := base()
	cExh[n-1] = Candle{TS: cExh[n-1].TS, Open: 1.050, High: 1.080, Low: 1.048, Close: 1.049, Volume: 1100}
	pat = detectCandlePattern(cExh, cExh, 1.00, 4.5, 0.8, 1.04, 1.02, 72, 1.1)
	if pat != PatternExhaustion {
		t.Fatalf("expected %s, got %s", PatternExhaustion, pat)
	}

	// 6. Breakdown below support
	cBd := base()
	cBd[n-1] = Candle{TS: cBd[n-1].TS, Open: 1.002, High: 1.004, Low: 0.975, Close: 0.980, Volume: 1800}
	pat = detectCandlePattern(cBd, cBd, 0.995, 0.0, 6.0, 1.00, 1.01, 35, 1.8)
	if pat != PatternBreakdown {
		t.Fatalf("expected %s, got %s", PatternBreakdown, pat)
	}
}

func TestChartBuyAndSellDecisions(t *testing.T) {
	now := int64(1700000000)

	// Construct clean uptrend on 1h, 15m, 5m with realistic pullbacks (RSI ~55-62) and breakout candle
	c1h := genTrendCandles(60, now-60*3600, 3600, 1.0, 0.005, 0.025, 2000)
	c15 := genTrendCandles(60, now-60*900, 900, 1.20, 0.0015, 0.028, 1000)
	c5 := genTrendCandles(40, now-40*300, 300, 1.30, 0.001, 0.012, 500)

	// Put a clear higher swing high resistance well above current price so R:R is strong
	c1h[35].High = 1.65
	c1h[35].Close = 1.50
	// Final closed 15m bar: bullish breakout with strong volume
	n15 := len(c15)
	hi12 := 0.0
	for i := n15 - 13; i < n15-1; i++ {
		if c15[i].High > hi12 {
			hi12 = c15[i].High
		}
	}
	// Two-bar consolidation pullback before breakout keeps RSI realistic (~58-64)
	c15[n15-6].Close = c15[n15-6].Open * 0.987
	c15[n15-6].Low = c15[n15-6].Close * 0.997
	c15[n15-5].Open = c15[n15-6].Close
	c15[n15-5].Close = c15[n15-5].Open * 0.988
	c15[n15-5].Low = c15[n15-5].Close * 0.997
	c15[n15-4].Open = c15[n15-5].Close
	c15[n15-4].Close = c15[n15-4].Open * 0.990
	c15[n15-4].Low = c15[n15-4].Close * 0.997
	c15[n15-3].Open = c15[n15-4].Close
	c15[n15-3].Close = c15[n15-3].Open * 0.991
	c15[n15-3].Low = c15[n15-3].Close * 0.997
	c15[n15-2].Open = c15[n15-3].Close
	c15[n15-2].Close = c15[n15-2].Open * 0.993
	c15[n15-2].Low = c15[n15-2].Close * 0.997
	c15[n15-1] = Candle{TS: c15[n15-1].TS, Open: hi12 * 0.996, High: hi12 * 1.015, Low: hi12 * 0.995, Close: hi12 * 1.011, Volume: 2100}
	c5[len(c5)-1].Open = hi12 * 1.008
	c5[len(c5)-1].Close = hi12 * 1.014
	c5[len(c5)-1].High = hi12 * 1.016
	c5[len(c5)-1].Low = hi12 * 1.007

	anBuy := AnalyzeChart(c1h, c15, c5, now, 0.12, true, profileFor(ProfileMedium), false, 0, 0)
	if !anBuy.ShouldBuy || anBuy.Verdict != VerdictBuy {
		t.Fatalf("expected COMPRAR in clean uptrend breakout, got verdict=%s score=%d reason=%s", anBuy.Verdict, anBuy.Score, anBuy.Reason)
	}
	if anBuy.SLPct < 2.2 || anBuy.SLPct > 5.0 {
		t.Fatalf("expected Mediano ATR SL within [2.2, 5.0], got %v", anBuy.SLPct)
	}

	// Spread above limit blocks buy
	anSpread := AnalyzeChart(c1h, c15, c5, now, 0.45, true, profileFor(ProfileMedium), false, 0, 0)
	if anSpread.ShouldBuy || anSpread.SpreadOK {
		t.Fatalf("expected spread filter to block buy")
	}

	// Open profitable position + exhaustion candle => VENDA (exaustão no gráfico)
	c15Exh := append([]Candle(nil), c15...)
	c15Exh[n15-1] = Candle{TS: c15Exh[n15-1].TS, Open: hi12 * 1.015, High: hi12 * 1.060, Low: hi12 * 1.012, Close: hi12 * 1.013, Volume: 1800}
	anSellExh := AnalyzeChart(c1h, c15Exh, c5, now, 0.12, true, profileFor(ProfileMedium), true, 2.5, 0)
	if !anSellExh.ShouldSell || anSellExh.Verdict != VerdictSell || anSellExh.SellReason != SellReasonExhaustion {
		t.Fatalf("expected exhaustion chart sell, got sell=%v verdict=%s reason=%s", anSellExh.ShouldSell, anSellExh.Verdict, anSellExh.SellReason)
	}

	// Open losing position + breakdown below support => VENDA (perda de estrutura)
	c15Bd := append([]Candle(nil), c15...)
	c15Bd[n15-1] = Candle{TS: c15Bd[n15-1].TS, Open: hi12 * 0.990, High: hi12 * 0.992, Low: hi12 * 0.910, Close: hi12 * 0.920, Volume: 2600}
	anSellBd := AnalyzeChart(c1h, c15Bd, c5, now, 0.12, true, profileFor(ProfileMedium), true, -1.2, 0)
	if !anSellBd.ShouldSell || anSellBd.Verdict != VerdictSell || anSellBd.SellReason != SellReasonBreakdown {
		t.Fatalf("expected breakdown chart sell, got sell=%v verdict=%s reason=%s", anSellBd.ShouldSell, anSellBd.Verdict, anSellBd.SellReason)
	}
}

func TestDowntrendBlocksBuy(t *testing.T) {
	now := int64(1700000000)
	c1h := genTrendCandles(60, now-60*3600, 3600, 2.0, -0.008, 0.01, 1500)
	c15 := genTrendCandles(60, now-60*900, 900, 1.4, -0.003, 0.008, 1000)
	c5 := genTrendCandles(40, now-40*300, 300, 1.2, -0.002, 0.004, 500)

	for _, pid := range []string{ProfileConservative, ProfileMedium, ProfileAggressive} {
		an := AnalyzeChart(c1h, c15, c5, now, 0.10, true, profileFor(pid), false, 0, 0)
		if an.ShouldBuy {
			t.Fatalf("profile %s should not buy in 1h+15m downtrend (score=%d, reason=%s)", pid, an.Score, an.Reason)
		}
		if an.Trend1h != TrendDown {
			t.Fatalf("expected Trend1h=Baixa, got %s", an.Trend1h)
		}
	}
}

func TestCooldownSetOnStopLoss(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	e := &Engine{
		market:        NewMarketClient(),
		statePath:     path,
		mode:          ChartMode,
		universe:      "all",
		profile:       ProfileMedium,
		cashUSD:       80,
		startingUSD:   100,
		cooldownUntil: make(map[string]int64),
		pairs: map[string]*PairSnapshot{
			"WIF": {Symbol: "WIF", Price: 1.0},
		},
		positions: []Position{
			{ID: "pos-1", Symbol: "WIF", Mint: AllTokens[0].Mint, Decimals: 6, Qty: 20, EntryPrice: 1.0, CostUSD: 20, Strategy: "Gráfico · Med."},
		},
	}
	// Close with STOP should activate cooldown for WIF
	_, err := e.executeClose("pos-1", "STOP", 0.95)
	if err != nil {
		t.Fatalf("executeClose failed: %v", err)
	}
	if e.cooldownUntil["WIF"] <= nowUnix() {
		t.Fatalf("expected cooldown set for WIF after STOP, got %d", e.cooldownUntil["WIF"])
	}
}

func TestProfileScoreThresholds(t *testing.T) {
	now := int64(1700000000)
	// Moderate uptrend on 1h, flat 15m with healthy RSI and good R:R -> score lands around 66-72
	c1h := genTrendCandles(60, now-60*3600, 3600, 1.0, 0.005, 0.025, 2000)
	c15 := genTrendCandles(60, now-60*900, 900, 1.30, 0.0002, 0.016, 1000)
	c5 := genTrendCandles(40, now-40*300, 300, 1.30, 0.0005, 0.008, 500)
	c1h[30].High = 1.60
	c1h[30].Close = 1.48

	anCons := AnalyzeChart(c1h, c15, c5, now, 0.10, true, profileFor(ProfileConservative), false, 0, 0)
	anMed := AnalyzeChart(c1h, c15, c5, now, 0.10, true, profileFor(ProfileMedium), false, 0, 0)
	anAgg := AnalyzeChart(c1h, c15, c5, now, 0.10, true, profileFor(ProfileAggressive), false, 0, 0)

	if anCons.Score < 56 {
		t.Fatalf("unexpectedly low score: %d", anCons.Score)
	}
	// Stricter profile must never buy when looser profile refuses (at same spread)
	if anCons.ShouldBuy && !anMed.ShouldBuy {
		t.Fatalf("Conservative bought when Medium did not (score=%d)", anCons.Score)
	}
	if anMed.ShouldBuy && !anAgg.ShouldBuy {
		t.Fatalf("Medium bought when Aggressive did not (score=%d)", anMed.Score)
	}
}
