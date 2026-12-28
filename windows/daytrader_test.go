package main

import (
	"strings"
	"testing"
	"time"
)

func TestAntiFOMOBlocksStretchedLong(t *testing.T) {
	agg := profileFor(ProfileAggressive)
	reason := longChaseReason(agg, 72.1, 3624, 3600, 8)
	if reason == "" || !strings.Contains(reason, "Topo esticado") {
		t.Fatalf("RSI 72.1 deveria bloquear LONG no topo, reason=%q", reason)
	}
	if longChaseReason(agg, 52, 3601, 3600, 8) != "" {
		t.Fatal("RSI 52 perto da EMA21 não é chase")
	}
	if shortChaseReason(agg, 28, 3570, 3600, 8) == "" {
		t.Fatal("SHORT esticado deveria ser bloqueado")
	}
}

func TestLiquidityGuardsBlockXAUEntries(t *testing.T) {
	agg := profileFor(ProfileAggressive)
	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC).Unix()
	if got := liquidityBlockReason(agg, 0.05, true, 1.1, now, true); !strings.Contains(got, "Spread alto") {
		t.Fatalf("spread 0.05%% deveria bloquear, got %q", got)
	}
	if got := liquidityBlockReason(agg, 0.01, true, 0.4, now, true); !strings.Contains(got, "Volume morto") {
		t.Fatalf("volume 0.4x deveria bloquear, got %q", got)
	}
	roll := time.Date(2026, 12, 23, 21, 55, 0, 0, time.UTC).Unix()
	if got := liquidityBlockReason(agg, 0.01, true, 1.1, roll, true); !strings.Contains(got, "Rollover") {
		t.Fatalf("21:55 UTC deveria bloquear novas entradas, got %q", got)
	}
	if liquidityBlockReason(agg, 0.01, true, 1.1, now, true) != "" {
		t.Fatal("spread 0.01, volume 1.1 e fora do rollover deveriam liberar")
	}
}

func TestHealthyPullbackEntersWithIntradayStops(t *testing.T) {
	agg := profileFor(ProfileAggressive)
	ok, label, boost := pullbackLongSetup(TrendUp, 3600.4, 3600.2, 3600.0, 3600.1, 52, 6, true, Candle{Open: 3599.6, Close: 3600.4, Low: 3599.4})
	if !ok || label != "Pullback EMA21" || boost < 12 {
		t.Fatalf("pullback saudável deveria pontuar: ok=%v label=%s boost=%d", ok, label, boost)
	}
	c15 := make([]Candle, 12)
	c5 := make([]Candle, 16)
	for i := range c15 {
		c15[i] = Candle{High: 3608, Low: 3594, Close: 3600, Volume: 1100}
	}
	for i := range c5 {
		c5[i] = Candle{High: 3606, Low: 3596, Close: 3600, Volume: 800}
	}
	sl := intradayStopPct(SideLong, 3600, 6, c5, c15)
	atrPct := 6.0 / 3600.0 * 100
	if sl < 0.9*atrPct-0.02 || sl > 1.8*atrPct+0.02 {
		t.Fatalf("SL intraday fora de 0.9–1.8 ATR: sl=%.3f atrPct=%.3f", sl, atrPct)
	}
	tp := takeProfitPct(sl, agg)
	if tp <= sl || tp > sl*1.6 {
		t.Fatalf("TP Arriscado deveria ser ~1.5x o risco, sl=%.3f tp=%.3f", sl, tp)
	}

	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC).Unix()
	c1h := makeForexSeriesEndingAt(3600, 0.02, 60, 3600, now, 100000)
	series15 := makeForexSeriesEndingAt(3600, 0.004, 60, 900, now, 50000)
	series5 := makeForexSeriesEndingAt(3600, 0.002, 60, 300, now, 20000)
	an := AnalyzeForexChart(c1h, series15, series5, now, 0.01, true, agg, "", 0, false, 0)
	if an.RSI15m >= 68 && an.ShouldBuy {
		t.Fatalf("não deveria comprar com RSI %.1f", an.RSI15m)
	}
	blocked := AnalyzeForexChart(c1h, series15, series5, now, 0.05, true, agg, "", 0, false, 0)
	if blocked.ShouldBuy || blocked.ShouldShort || !strings.Contains(blocked.Reason, "Spread alto") {
		t.Fatalf("spread 0.05 deveria bloquear entrada XAUUSD: buy=%v short=%v reason=%s", blocked.ShouldBuy, blocked.ShouldShort, blocked.Reason)
	}
	roll := AnalyzeForexChart(c1h, series15, series5, time.Date(2026, 12, 21, 21, 55, 0, 0, time.UTC).Unix(), 0.01, true, agg, "", 0, false, 0)
	if roll.ShouldBuy || roll.ShouldShort || !strings.Contains(roll.Reason, "Rollover") {
		t.Fatalf("rollover deveria bloquear novas entradas: %s", roll.Reason)
	}
}
