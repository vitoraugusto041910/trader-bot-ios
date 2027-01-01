package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeForexSeriesEndingAt(endPrice, stepPct float64, n int, stepSec int64, endTS int64, vol float64) []Candle {
	raw := makeForexSeries(endPrice, stepPct, n, stepSec, endTS, vol)
	if len(raw) == 0 || raw[len(raw)-1].Close <= 0 {
		return raw
	}
	scale := endPrice / raw[len(raw)-1].Close
	for i := range raw {
		raw[i].Open = round2(raw[i].Open * scale)
		raw[i].High = round2(raw[i].High * scale)
		raw[i].Low = round2(raw[i].Low * scale)
		raw[i].Close = round2(raw[i].Close * scale)
	}
	return raw
}

func makeForexSeries(startPrice, stepPct float64, n int, stepSec int64, endTS int64, vol float64) []Candle {
	out := make([]Candle, n)
	p := startPrice
	startTS := endTS - int64(n)*stepSec
	for i := 0; i < n; i++ {
		o := p
		// Realistic zigzag waves around trend so RSI stays 45..62 and swing pivots form cleanly
		wave := math.Sin(float64(i)*0.95) * 0.0032
		c := o * (1.0 + stepPct/100.0 + wave)
		hi := math.Max(o, c) * 1.0015
		lo := math.Min(o, c) * 0.9985
		out[i] = Candle{
			TS:     startTS + int64(i)*stepSec,
			Open:   round2(o),
			High:   round2(hi),
			Low:    round2(lo),
			Close:  round2(c),
			Volume: vol,
		}
		p = c
	}
	return out
}

func TestForexWeekendDetection(t *testing.T) {
	// 2026-12-18 is Friday
	friOpen := time.Date(2026, 12, 18, 21, 59, 0, 0, time.UTC).Unix()
	friClosed := time.Date(2026, 12, 18, 22, 0, 0, 0, time.UTC).Unix()
	satClosed := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC).Unix()
	sunClosed := time.Date(2026, 12, 20, 21, 59, 0, 0, time.UTC).Unix()
	sunOpen := time.Date(2026, 12, 20, 22, 0, 0, 0, time.UTC).Unix()
	monOpen := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC).Unix()

	if isForexMarketClosed(friOpen) {
		t.Fatalf("Friday 21:59 UTC should be open")
	}
	if !isForexMarketClosed(friClosed) {
		t.Fatalf("Friday 22:00 UTC should be closed")
	}
	if !isForexMarketClosed(satClosed) {
		t.Fatalf("Saturday should be closed")
	}
	if !isForexMarketClosed(sunClosed) {
		t.Fatalf("Sunday 21:59 UTC should be closed")
	}
	if isForexMarketClosed(sunOpen) {
		t.Fatalf("Sunday 22:00 UTC should be open")
	}
	if isForexMarketClosed(monOpen) {
		t.Fatalf("Monday 14:00 UTC should be open")
	}
}

func TestForexAnalyzeChartLongAndShort(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC).Unix()
	prof := profileFor(ProfileMedium)

	// 1. Strong Uptrend -> LONG (all 3 timeframes aligned at $3600)
	c1hUp := makeForexSeriesEndingAt(3600, 0.06, 60, 3600, now, 100000)
	c15Up := makeForexSeriesEndingAt(3600, 0.025, 60, 900, now, 50000)
	c5Up := makeForexSeriesEndingAt(3600, 0.01, 60, 300, now, 20000)
	// Inject clean bullish breakout candle on last closed 15m bar with high volume
	last15 := &c15Up[len(c15Up)-1]
	last15.Open = last15.Close * 0.998
	last15.Close = last15.High * 1.0025
	last15.High = last15.Close * 1.0005
	last15.Volume = 120000
	c5Up[len(c5Up)-1].Close = last15.Close
	c5Up[len(c5Up)-1].Open = last15.Close * 0.999

	anUp := AnalyzeForexChart(c1hUp, c15Up, c5Up, now, 0.02, true, prof, "", 0, false, 0)
	if !anUp.ShouldBuy || anUp.Direction != SideLong || anUp.Verdict != VerdictBuy {
		t.Fatalf("expected LONG buy in uptrend, got verdict=%s dir=%s score=%d rr=%.2f rsi=%.1f reason=%s",
			anUp.Verdict, anUp.Direction, anUp.Score, anUp.RRRatio, anUp.RSI15m, anUp.Reason)
	}

	// 2. Strong Downtrend -> SHORT (all 3 timeframes aligned at $3600)
	c1hDn := makeForexSeriesEndingAt(3600, -0.04, 60, 3600, now, 100000)
	c15Dn := makeForexSeriesEndingAt(3600, -0.012, 60, 900, now, 50000)
	c5Dn := makeForexSeriesEndingAt(3600, -0.006, 60, 300, now, 20000)
	// Inject clean bearish continuation with volume, RSI above the chase floor.
	last15Dn := &c15Dn[len(c15Dn)-1]
	last15Dn.Open = last15Dn.Close * 1.001
	last15Dn.Close = last15Dn.Open * 0.9988
	last15Dn.Low = last15Dn.Close * 0.9996
	last15Dn.High = last15Dn.Open * 1.0003
	last15Dn.Volume = 120000
	c5Dn[len(c5Dn)-1].Close = last15Dn.Close
	c5Dn[len(c5Dn)-1].Open = last15Dn.Close * 1.001

	anDn := AnalyzeForexChart(c1hDn, c15Dn, c5Dn, now, 0.02, true, prof, "", 0, false, 0)
	if !anDn.ShouldShort || anDn.Direction != SideShort || anDn.Verdict != VerdictShort {
		t.Fatalf("expected SHORT in downtrend, got verdict=%s dir=%s score=%d rr=%.2f rsi=%.1f reason=%s",
			anDn.Verdict, anDn.Direction, anDn.Score, anDn.RRRatio, anDn.RSI15m, anDn.Reason)
	}

	// 3. Weekend closure -> AGUARDAR, no entries
	anWknd := AnalyzeForexChart(c1hUp, c15Up, c5Up, now, 0.02, true, prof, "", 0, true, 0)
	if anWknd.ShouldBuy || anWknd.ShouldShort || !anWknd.ForexClosed || anWknd.Verdict != VerdictWait {
		t.Fatalf("expected weekend block, got verdict=%s buy=%v short=%v closed=%v",
			anWknd.Verdict, anWknd.ShouldBuy, anWknd.ShouldShort, anWknd.ForexClosed)
	}

	// 4. SHORT exit on bullish breakout
	anShortExit := AnalyzeForexChart(c1hUp, c15Up, c5Up, now, 0.02, true, prof, SideShort, -1.5, false, 0)
	if !anShortExit.ShouldSell || anShortExit.Verdict != VerdictClose {
		t.Fatalf("expected SHORT close on bullish breakout, got verdict=%s sell=%v reason=%s",
			anShortExit.Verdict, anShortExit.ShouldSell, anShortExit.Reason)
	}
}

func TestForexShortPnLAndTrailingStopMath(t *testing.T) {
	e := &Engine{
		market:        NewMarketClient(),
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		universe:      "forex",
		mode:          ChartMode,
		profile:       ProfileMedium, // 3x leverage, trail act 0.70%, dist 0.35%
		cashUSD:       800.0,
		startingUSD:   1000.0,
		pairs:         map[string]*PairSnapshot{"XAUUSD": {Symbol: "XAUUSD", AssetClass: AssetClassForex, Price: 3600.0}},
		cooldownUntil: make(map[string]int64),
	}

	// Open SHORT XAUUSD at $3600 with $200 margin at 3x leverage ($600 notional => 1/6 oz)
	pos := Position{
		ID:           "pos-short-1",
		Symbol:       "XAUUSD",
		Side:         SideShort,
		AssetClass:   AssetClassForex,
		Leverage:     3.0,
		NotionalUSD:  600.0,
		Qty:          600.0 / 3600.0,
		EntryPrice:   3600.0,
		CurrentPrice: 3600.0,
		PeakPrice:    3600.0,
		CostUSD:      200.0,
		StopLoss:     3600.0 * 1.005, // 3618.0
		TrailActPct:  0.70,
		TrailDistPct: 0.35,
		OpenedAt:     nowUnix(),
		Strategy:     "Gráfico · Med.",
	}
	e.positions = []Position{pos}

	// Price drops 1.0% to $3564 -> SHORT gains 1% * $600 = +$6.00 (+3.0% on $200 margin)
	e.updatePositionsMarkLocked(map[string]float64{"XAUUSD": 3564.0})
	p := e.positions[0]
	if math.Abs(p.UnrealizedUSD-6.0) > 0.05 {
		t.Fatalf("expected +$6.00 SHORT unrealized PnL, got $%.4f", p.UnrealizedUSD)
	}
	if math.Abs(p.UnrealizedPct-3.0) > 0.05 {
		t.Fatalf("expected +3.0%% SHORT return on margin, got %.2f%%", p.UnrealizedPct)
	}
	if !p.TrailingActive {
		t.Fatalf("expected SHORT trailing stop to activate after 1.0%% drop (act=0.70%%)")
	}
	expectedTrailSL := 3564.0 * 1.0035 // 3576.474, which is BELOW initial SL 3618!
	if math.Abs(p.StopLoss-expectedTrailSL) > 0.1 {
		t.Fatalf("expected SHORT trailing SL ~%.2f, got %.2f", expectedTrailSL, p.StopLoss)
	}
	// Equity should be 800 cash + 200 margin + 6 PnL = 1006
	eq := e.equityLocked()
	if math.Abs(eq-1006.0) > 0.05 {
		t.Fatalf("expected equity $1006.00, got $%.2f", eq)
	}

	// Price drops further to $3528 (-2.0%) -> PeakPrice moves down, SL tightens down further
	prevSL := p.StopLoss
	e.updatePositionsMarkLocked(map[string]float64{"XAUUSD": 3528.0})
	p2 := e.positions[0]
	if p2.StopLoss >= prevSL {
		t.Fatalf("expected SHORT trailing SL to move DOWN from %.2f, got %.2f", prevSL, p2.StopLoss)
	}
}

func TestForexProfileLeverageAndMT5Endpoints(t *testing.T) {
	if profileFor(ProfileConservative).ForexLeverage != 2.0 {
		t.Fatalf("expected Conservador leverage 2x")
	}
	if profileFor(ProfileMedium).ForexLeverage != 3.0 {
		t.Fatalf("expected Mediano leverage 3x")
	}
	if profileFor(ProfileAggressive).ForexLeverage != 5.0 {
		t.Fatalf("expected Arriscado leverage 5x")
	}

	e := &Engine{
		clock:         func() time.Time { return time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC) },
		market:        NewMarketClient(),
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		universe:      "forex",
		mode:          ChartMode,
		profile:       ProfileMedium,
		cashUSD:       1000.0,
		startingUSD:   1000.0,
		pairs:         make(map[string]*PairSnapshot),
		cooldownUntil: make(map[string]int64),
	}
	e.pairs["XAUUSD"] = &PairSnapshot{
		Symbol:     "XAUUSD",
		AssetClass: AssetClassForex,
		Price:      3610.0,
		SpreadPct:  0.02,
		UpdatedAt:  time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC).Unix(),
		Analysis: &ChartAnalysis{
			Score:       76,
			Direction:   SideShort,
			Verdict:     VerdictShort,
			ShouldShort: true,
			SLPct:       0.50,
			TPPct:       1.00,
			Reason:      "SHORT · Baixa no 1h + Perda de estrutura",
			ForexClosed: false,
		},
	}

	baseURL, srv, err := startHTTPServer(deskFromEngine(e), 0)
	if err != nil {
		t.Fatalf("startHTTPServer: %v", err)
	}
	defer srv.Close()

	// Check /api/mt5/signal
	resp, err := http.Get(baseURL + "api/mt5/signal")
	if err != nil {
		t.Fatalf("GET /api/mt5/signal: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var sig MT5SignalPayload
	if err := json.NewDecoder(resp.Body).Decode(&sig); err != nil {
		t.Fatalf("decode signal: %v", err)
	}
	if sig.Symbol != "XAUUSD" || sig.Action != "SELL" || sig.Direction != SideShort || sig.Score != 76 {
		t.Fatalf("unexpected MT5 signal: %+v", sig)
	}
	if sig.StopLoss <= sig.Entry || sig.TakeProfit >= sig.Entry {
		t.Fatalf("expected SHORT SL > Entry > TP, got entry=%.2f sl=%.2f tp=%.2f", sig.Entry, sig.StopLoss, sig.TakeProfit)
	}
	if sig.SignalID == "" {
		t.Fatalf("expected non-empty signal_id")
	}

	// Check /api/mt5/status
	resp2, err := http.Get(baseURL + "api/mt5/status")
	if err != nil {
		t.Fatalf("GET /api/mt5/status: %v", err)
	}
	defer resp2.Body.Close()
	var st MT5StatusPayload
	if err := json.NewDecoder(resp2.Body).Decode(&st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.BridgeReady || st.Symbol != "XAUUSD" || st.EAFile != "mt5/TraderBotXAUUSD.mq5" {
		t.Fatalf("unexpected MT5 status: %+v", st)
	}
}

func TestForexStateMigrationBackwardCompatible(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	legacyJSON := `{
  "cash_usd": 800,
  "starting_usd": 1000,
  "universe": "all",
  "mode": "chart",
  "profile": "medium",
  "version": 3,
  "positions": [
    {
      "id": "pos-1",
      "symbol": "WIF",
      "qty": 100,
      "entry_price": 2.0,
      "current_price": 2.0,
      "cost_usd": 200.0
    }
  ]
}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Engine{
		statePath:     path,
		universe:      "all",
		mode:          ChartMode,
		profile:       DefaultProfile,
		cashUSD:       StartingBalance,
		startingUSD:   StartingBalance,
		cooldownUntil: make(map[string]int64),
		pairs:         make(map[string]*PairSnapshot),
	}
	e.loadState()
	if len(e.positions) != 1 {
		t.Fatalf("expected 1 migrated position")
	}
	p := e.positions[0]
	if p.Side != SideLong || p.Leverage != 1.0 || p.AssetClass != AssetClassSolana || p.NotionalUSD != 200.0 {
		t.Fatalf("unexpected migrated position: %+v", p)
	}
}

func TestXAUUSDRegimeBacktest(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC).Unix()
	prof := profileFor(ProfileMedium)

	// 1. Uptrend regime: evaluate across 20 steps, expect LONG signals and 0 SHORT signals
	upLongs, upShorts := 0, 0
	c1hUp := makeForexSeriesEndingAt(3600, 0.06, 80, 3600, now, 100000)
	c15Up := makeForexSeriesEndingAt(3600, 0.025, 80, 900, now, 50000)
	c5Up := makeForexSeriesEndingAt(3600, 0.01, 80, 300, now, 20000)
	for i := 55; i < 78; i++ {
		sub15 := make([]Candle, i)
		copy(sub15, c15Up[:i])
		if i%4 == 0 {
			sub15[i-1].Open = sub15[i-1].Close * 0.998
			sub15[i-1].Close = sub15[i-1].High * 1.0025
			sub15[i-1].High = sub15[i-1].Close * 1.0005
			sub15[i-1].Volume = 110000
		}
		an := AnalyzeForexChart(c1hUp[:i], sub15, c5Up[:i], sub15[i-1].TS+1000, 0.02, true, prof, "", 0, false, 0)
		if an.ShouldBuy {
			upLongs++
		}
		if an.ShouldShort {
			upShorts++
		}
	}
	if upLongs == 0 || upShorts != 0 {
		t.Fatalf("uptrend backtest expected LONGs>0 and SHORTs==0, got longs=%d shorts=%d", upLongs, upShorts)
	}

	// 2. Downtrend regime: evaluate across 20 steps, expect SHORT signals and 0 LONG signals
	dnLongs, dnShorts := 0, 0
	c1hDn := makeForexSeriesEndingAt(3600, -0.06, 80, 3600, now, 100000)
	c15Dn := makeForexSeriesEndingAt(3600, -0.025, 80, 900, now, 50000)
	c5Dn := makeForexSeriesEndingAt(3600, -0.01, 80, 300, now, 20000)
	for i := 55; i < 78; i++ {
		sub15 := make([]Candle, i)
		copy(sub15, c15Dn[:i])
		if i%4 == 0 {
			sub15[i-1].Open = sub15[i-1].Close * 1.002
			sub15[i-1].Close = sub15[i-1].Low * 0.9975
			sub15[i-1].Low = sub15[i-1].Close * 0.9995
			sub15[i-1].Volume = 110000
		}
		an := AnalyzeForexChart(c1hDn[:i], sub15, c5Dn[:i], sub15[i-1].TS+1000, 0.02, true, prof, "", 0, false, 0)
		if an.ShouldBuy {
			dnLongs++
		}
		if an.ShouldShort {
			dnShorts++
		}
	}
	if dnShorts == 0 || dnLongs != 0 {
		t.Fatalf("downtrend backtest expected SHORTs>0 and LONGs==0, got longs=%d shorts=%d", dnLongs, dnShorts)
	}

	// 3. Choppy/flat regime: SUP/RES no longer hard-block, but caution still rises by profile.
	c1hCh := makeForexSeries(3600, 0.0, 80, 3600, now, 50000)
	c15Ch := makeForexSeries(3600, 0.0, 80, 900, now, 25000)
	c5Ch := makeForexSeries(3600, 0.0, 80, 300, now, 10000)
	countChop := func(pid string) int {
		n := 0
		p := profileFor(pid)
		for i := 55; i < 78; i++ {
			an := AnalyzeForexChart(c1hCh[:i], c15Ch[:i], c5Ch[:i], c15Ch[i-1].TS+1000, 0.02, true, p, "", 0, false, 0)
			if strings.Contains(an.Reason, "Perto da resistência") || strings.Contains(an.Reason, "Perto do suporte") {
				t.Fatalf("%s ainda bloqueia por SUP/RES: %s", pid, an.Reason)
			}
			if an.ShouldBuy || an.ShouldShort {
				n++
			}
		}
		return n
	}
	chopAgg := countChop(ProfileAggressive)
	chopMed := countChop(ProfileMedium)
	chopCons := countChop(ProfileConservative)
	if chopCons > chopMed || chopMed > chopAgg {
		t.Fatalf("cautela no lateral deve seguir Conservador <= Mediano <= Arriscado, got cons=%d med=%d agg=%d", chopCons, chopMed, chopAgg)
	}
	t.Logf("XAUUSD Regime Backtest PASS: Uptrend(L=%d,S=%d) Downtrend(L=%d,S=%d) Choppy(agg=%d med=%d cons=%d)",
		upLongs, upShorts, dnLongs, dnShorts, chopAgg, chopMed, chopCons)
}

func newMT5MirrorEngine() *Engine {
	return &Engine{
		clock:    func() time.Time { return time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC) },
		market:   NewMarketClient(),
		universe: "forex",
		mode:     ChartMode,
		profile:  ProfileMedium,
		pairs: map[string]*PairSnapshot{
			"XAUUSD": {
				Symbol:     "XAUUSD",
				AssetClass: AssetClassForex,
				Price:      3600,
				SpreadPct:  0.02,
				UpdatedAt:  time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC).Unix(),
				Analysis: &ChartAnalysis{
					Score:    40,
					Verdict:  VerdictWait,
					SLPct:    0.50,
					TPPct:    1.00,
					Reason:   "aguardando",
				},
			},
		},
	}
}

func TestMT5SignalMirrorsOpenPositionAndRecentClose(t *testing.T) {
	testNow := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC).Unix()
	opened := testNow - 40

	eLong := newMT5MirrorEngine()
	eLong.pairs["XAUUSD"].Analysis.ShouldShort = true
	eLong.positions = []Position{{
		ID: "pos-long", Symbol: "XAUUSD", Side: SideLong, AssetClass: AssetClassForex,
		Leverage: 10, EntryPrice: 3600, StopLoss: 3570, TakeProfit: 3660, OpenedAt: opened,
	}}
	sig := eLong.BuildMT5Signal()
	if sig.Action != "BUY" || sig.Direction != SideLong {
		t.Fatalf("open LONG must mirror BUY, got %+v", sig)
	}
	if sig.SignalID != fmt.Sprintf("xau-%s-BUY-pos-%d", ProfileMedium, opened) {
		t.Fatalf("LONG signal id = %s", sig.SignalID)
	}
	if sig.Score < 65 || sig.Score != 80 {
		t.Fatalf("score below 65 must be raised to 80, got %d", sig.Score)
	}
	if sig.Entry != 3600 || sig.StopLoss != 3570 || sig.TakeProfit != 3660 || sig.Leverage != 10 {
		t.Fatalf("LONG levels: %+v", sig)
	}
	if sig.StopLoss >= sig.Entry || sig.TakeProfit <= sig.Entry || sig.SLPct <= 0 || sig.TPPct <= 0 {
		t.Fatalf("LONG SL/TP invalid: %+v", sig)
	}

	eShort := newMT5MirrorEngine()
	eShort.pairs["XAUUSD"].Analysis.Score = 72
	eShort.positions = []Position{{
		ID: "pos-short", Symbol: "XAUUSD", Side: SideShort, AssetClass: AssetClassForex,
		Leverage: 20, EntryPrice: 3600, StopLoss: 3636, TakeProfit: 3528, OpenedAt: opened,
	}}
	sig = eShort.BuildMT5Signal()
	if sig.Action != "SELL" || sig.Direction != SideShort || sig.Score != 72 {
		t.Fatalf("open SHORT must mirror SELL with analysis score, got %+v", sig)
	}
	if sig.SignalID != fmt.Sprintf("xau-%s-SELL-pos-%d", ProfileMedium, opened) {
		t.Fatalf("SHORT signal id = %s", sig.SignalID)
	}
	if sig.StopLoss <= sig.Entry || sig.TakeProfit >= sig.Entry {
		t.Fatalf("SHORT SL/TP invalid: %+v", sig)
	}
	again := eShort.BuildMT5Signal()
	if again.SignalID != sig.SignalID {
		t.Fatalf("position signal id must stay stable: %s vs %s", sig.SignalID, again.SignalID)
	}

	eClose := newMT5MirrorEngine()
	eClose.pairs["XAUUSD"].Analysis.ShouldSell = true
	eClose.pairs["XAUUSD"].Analysis.SellReason = SellReasonBreakdown
	eClose.positions = []Position{{
		ID: "pos-exit", Symbol: "XAUUSD", Side: SideLong, AssetClass: AssetClassForex,
		EntryPrice: 3600, StopLoss: 3570, TakeProfit: 3660, OpenedAt: opened,
	}}
	sig = eClose.BuildMT5Signal()
	if sig.Action != "CLOSE" || sig.Direction != SideLong || sig.Reason != SellReasonBreakdown {
		t.Fatalf("ShouldSell must CLOSE the open position, got %+v", sig)
	}
	if sig.SignalID != fmt.Sprintf("xau-%s-CLOSE-pos-%d", ProfileMedium, opened) {
		t.Fatalf("CLOSE signal id = %s", sig.SignalID)
	}

	closedAt := testNow - 30
	eHist := newMT5MirrorEngine()
	eHist.trades = []TradeRecord{{
		Symbol: "XAUUSD", Side: SideLong, ExitReason: "STOP", ClosedAt: closedAt,
	}}
	sig = eHist.BuildMT5Signal()
	if sig.Action != "CLOSE" || sig.Reason != "STOP" {
		t.Fatalf("recent close must emit CLOSE, got %+v", sig)
	}
	if sig.SignalID != fmt.Sprintf("xau-%s-CLOSE-hist-%d", ProfileMedium, closedAt) {
		t.Fatalf("hist CLOSE signal id = %s", sig.SignalID)
	}

	eOld := newMT5MirrorEngine()
	eOld.trades = []TradeRecord{{
		Symbol: "XAUUSD", Side: SideShort, ExitReason: "ALVO", ClosedAt: testNow - 180,
	}}
	sig = eOld.BuildMT5Signal()
	if sig.Action != "HOLD" {
		t.Fatalf("close older than 120s must HOLD, got %+v", sig)
	}

	eWeek := newMT5MirrorEngine()
	eWeek.pairs["XAUUSD"].Analysis.ForexClosed = true
	eWeek.positions = []Position{{
		Symbol: "XAUUSD", Side: SideLong, EntryPrice: 3600, StopLoss: 3570, TakeProfit: 3660, OpenedAt: opened,
	}}
	sig = eWeek.BuildMT5Signal()
	if !sig.ForexClosed || sig.Action != "HOLD" {
		t.Fatalf("ForexClosed must force HOLD even with an open position, got %+v", sig)
	}
}

func TestXAUUSDLiveDataSource(t *testing.T) {
	m := NewMarketClient()
	q, err := m.GetXAUQuote()
	if err != nil {
		t.Fatalf("GetXAUQuote failed: %v", err)
	}
	if q.Mid < 1000 || q.Mid > 10000 {
		t.Fatalf("unexpected XAUUSD live price: %.2f (source=%s)", q.Mid, q.Source)
	}
	c1h, err := m.GetXAUCandles("1h", 60)
	if err != nil || len(c1h) < 25 {
		t.Fatalf("GetXAUCandles 1h failed: err=%v len=%d", err, len(c1h))
	}
	c15, err := m.GetXAUCandles("15m", 60)
	if err != nil || len(c15) < 25 {
		t.Fatalf("GetXAUCandles 15m failed: err=%v len=%d", err, len(c15))
	}
	c5, err := m.GetXAUCandles("5m", 60)
	if err != nil || len(c5) < 25 {
		t.Fatalf("GetXAUCandles 5m failed: err=%v len=%d", err, len(c5))
	}
	an := AnalyzeForexChart(c1h, c15, c5, nowUnix(), q.SpreadPct, true, profileFor(ProfileMedium), "", 0, isForexMarketClosed(nowUnix()), 0)
	t.Logf("LIVE XAUUSD OK: source=%s bid=%.2f ask=%.2f mid=%.2f spread=%.3f%% | candles(1h=%d,15m=%d,5m=%d) | analysis=%s score=%d (%s)",
		q.Source, q.Bid, q.Ask, q.Mid, q.SpreadPct, len(c1h), len(c15), len(c5), an.Verdict, an.Score, an.Reason)
}
