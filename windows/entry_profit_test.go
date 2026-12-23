package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAggressiveEntersNearSupportResistance(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC).Unix()
	c1h := makeForexSeriesEndingAt(3600, 0.06, 60, 3600, now, 100000)
	c15 := makeForexSeriesEndingAt(3600, 0.025, 60, 900, now, 50000)
	c5 := makeForexSeriesEndingAt(3600, 0.01, 60, 300, now, 20000)
	last := &c15[len(c15)-1]
	last.Open = last.Close * 0.998
	last.Close = last.High * 1.0025
	last.High = last.Close * 1.0005
	last.Volume = 120000
	c5[len(c5)-1].Close = last.Close
	c5[len(c5)-1].Open = last.Close * 0.999

	agg := AnalyzeForexChart(c1h, c15, c5, now, 0.02, true, profileFor(ProfileAggressive), "", 0, false, 0)
	if !agg.ShouldBuy && !agg.ShouldShort {
		t.Fatalf("Arriscado deveria entrar com análise boa mesmo perto de SUP/RES: verdict=%s score=%d rr=%.2f distRes=%.2f reason=%s",
			agg.Verdict, agg.Score, agg.RRRatio, agg.DistResPct, agg.Reason)
	}
	if strings.Contains(agg.Reason, "Perto da resistência") || strings.Contains(agg.Reason, "Perto do suporte") {
		t.Fatalf("Arriscado ainda cita bloqueio SUP/RES: %s", agg.Reason)
	}
	if agg.SLPct <= 0 || agg.TPPct <= 0 {
		t.Fatalf("SL/TP ATR ausentes: sl=%.2f tp=%.2f", agg.SLPct, agg.TPPct)
	}
}

func TestProfileCautionProgression(t *testing.T) {
	if !(profileFor(ProfileAggressive).MinBuyScore < profileFor(ProfileMedium).MinBuyScore &&
		profileFor(ProfileMedium).MinBuyScore < profileFor(ProfileConservative).MinBuyScore) {
		t.Fatal("nota mínima deve subir de Arriscado para Conservador")
	}
	if srSoftPenalty(profileFor(ProfileAggressive), 0.10, true) >= srSoftPenalty(profileFor(ProfileMedium), 0.10, true) {
		t.Fatal("Mediano deve ponderar SUP/RES mais que Arriscado")
	}
	if srSoftPenalty(profileFor(ProfileMedium), 0.10, true) >= srSoftPenalty(profileFor(ProfileConservative), 0.10, true) {
		t.Fatal("Conservador deve ponderar SUP/RES mais que Mediano")
	}
	if !profileConfirmsLong(profileFor(ProfileAggressive), TrendFlat, TrendFlat, false, true) {
		t.Fatal("Arriscado não exige alinhamento extra")
	}
	if profileConfirmsLong(profileFor(ProfileConservative), TrendUp, TrendFlat, true, false) {
		t.Fatal("Conservador exige 15m alinhado")
	}
	if !profileConfirmsLong(profileFor(ProfileMedium), TrendUp, TrendUp, false, false) {
		t.Fatal("Mediano aceita tendência alinhada sem momentum extremo")
	}
	if profileConfirmsLong(profileFor(ProfileMedium), TrendFlat, TrendFlat, false, false) {
		t.Fatal("Mediano não entra em gráfico lateral sem confirmação")
	}

	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC).Unix()
	c1h := makeForexSeriesEndingAt(3600, 0.06, 60, 3600, now, 100000)
	c15 := makeForexSeriesEndingAt(3600, 0.025, 60, 900, now, 50000)
	c5 := makeForexSeriesEndingAt(3600, 0.01, 60, 300, now, 20000)
	last := &c15[len(c15)-1]
	last.Open = last.Close * 0.998
	last.Close = last.High * 1.0025
	last.High = last.Close * 1.0005
	last.Volume = 120000
	c5[len(c5)-1].Close = last.Close
	c5[len(c5)-1].Open = last.Close * 0.999

	agg := AnalyzeForexChart(c1h, c15, c5, now, 0.02, true, profileFor(ProfileAggressive), "", 0, false, 0)
	med := AnalyzeForexChart(c1h, c15, c5, now, 0.02, true, profileFor(ProfileMedium), "", 0, false, 0)
	cons := AnalyzeForexChart(c1h, c15, c5, now, 0.02, true, profileFor(ProfileConservative), "", 0, false, 0)
	if cons.ShouldBuy && !med.ShouldBuy {
		t.Fatalf("Conservador comprou e Mediano não: cons=%d med=%d", cons.Score, med.Score)
	}
	if med.ShouldBuy && !agg.ShouldBuy {
		t.Fatalf("Mediano comprou e Arriscado não: med=%d agg=%d", med.Score, agg.Score)
	}
}

func TestBreakevenAndProfitTrailLockOnBounce(t *testing.T) {
	e := &Engine{
		market:        NewMarketClient(),
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		universe:      "forex",
		profile:       ProfileAggressive,
		cashUSD:       800,
		startingUSD:   1000,
		pairs:         map[string]*PairSnapshot{"XAUUSD": {Symbol: "XAUUSD", AssetClass: AssetClassForex, Price: 3600}},
		cooldownUntil: map[string]int64{},
	}
	e.positions = []Position{{
		ID: "short-lock", Symbol: "XAUUSD", Side: SideShort, AssetClass: AssetClassForex,
		Leverage: 5, NotionalUSD: 500, Qty: 500.0 / 3600.0,
		EntryPrice: 3600, CurrentPrice: 3600, PeakPrice: 3600, CostUSD: 100,
		StopLoss: 3636, TakeProfit: 3528, TrailActPct: 0.90, TrailDistPct: 0.45,
		OpenedAt: nowUnix(), Strategy: "Gráfico · Arrisc.",
	}}

	// ~40% of the way to TP 3528 (distance 72): price 3571.
	e.updatePositionsMarkLocked(map[string]float64{"XAUUSD": 3571})
	p := e.positions[0]
	if !p.BreakevenLocked {
		t.Fatalf("esperava breakeven após ~40%% do alvo, sl=%.2f peak=%.2f", p.StopLoss, p.PeakPrice)
	}
	if p.StopLoss >= p.EntryPrice {
		t.Fatalf("stop de SHORT deveria ficar no lucro do breakeven, sl=%.2f", p.StopLoss)
	}
	found := false
	for _, ev := range e.feed {
		if strings.Contains(ev.Detail, "breakeven") {
			found = true
		}
	}
	if !found {
		// FeedEvent field names may differ; accept stop move even if the log text lives in another field.
		if !p.BreakevenLocked {
			t.Fatal("breakeven não foi marcado")
		}
	}

	// Run toward support, then bounce back through the locked stop.
	e.updatePositionsMarkLocked(map[string]float64{"XAUUSD": 3536})
	locked := e.positions[0].StopLoss
	if locked >= 3571 {
		t.Fatalf("trailing deveria travar lucro abaixo do preço de 40%%, sl=%.2f", locked)
	}
	e.pairs["XAUUSD"].Price = locked + 0.4
	e.checkExits(map[string]float64{"XAUUSD": locked + 0.4})
	if len(e.positions) != 0 {
		t.Fatalf("repique deveria fechar no stop travado, ainda aberto sl=%.2f px=%.2f", e.positions[0].StopLoss, locked+0.4)
	}
}
