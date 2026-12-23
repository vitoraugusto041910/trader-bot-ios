package main

import (
	"strings"
	"testing"
	"time"
)

func TestAggressiveReversalClearsLaggingHourlyScore(t *testing.T) {
	agg := profileFor(ProfileAggressive)
	// Observed live case: 1h still Baixa dragged the LONG score to 55/100.
	lagging := 55
	relieved := lagging + (20 - hourlyDrag(agg, true))
	if hourlyDrag(agg, bullishReversalLive(TrendUp, true, 63.3)) != 4 {
		t.Fatalf("Arriscado deveria reduzir o arrasto do 1h na virada")
	}
	if relieved < agg.MinBuyScore {
		t.Fatalf("virada 15m Alta + momentum + RSI 63.3 deveria passar de 55 para >= %d, veio %d", agg.MinBuyScore, relieved)
	}
	if !reversalClearsHourlyVeto(agg, bullishReversalLive(TrendUp, true, 63.3)) {
		t.Fatal("Arriscado não deve ficar vetado pelo 1h atrasado quando a virada está confirmada")
	}
	if reversalClearsHourlyVeto(profileFor(ProfileConservative), true) {
		t.Fatal("Conservador continua exigindo alinhamento do 1h")
	}
	if hourlyDrag(profileFor(ProfileMedium), true) <= hourlyDrag(agg, true) {
		t.Fatal("Mediano deve continuar mais cauteloso que Arriscado no arrasto do 1h")
	}
	if hourlyDrag(profileFor(ProfileConservative), true) <= hourlyDrag(profileFor(ProfileMedium), true) {
		t.Fatal("Conservador deve continuar mais cauteloso que Mediano no arrasto do 1h")
	}
}

func TestStructureFlipExitAndAntiWhipsaw(t *testing.T) {
	if structureFlipAgainstShort(TrendUp, true, 57, 30) {
		t.Fatal("RSI 57 com posição de 30s não deve girar por ruído")
	}
	if !structureFlipAgainstShort(TrendUp, true, 57, 180) {
		t.Fatal("SHORT deve fechar quando 15m/5m viram alta e a posição já passou do anti-chicote")
	}
	if !structureFlipAgainstShort(TrendUp, true, 63.3, 20) {
		t.Fatal("RSI 63.3 é confirmação clara e pode encerrar o SHORT mesmo cedo")
	}
	if structureFlipAgainstLong(TrendDown, false, 42, 180) {
		t.Fatal("LONG não fecha sem momentum de baixa")
	}
	if !structureFlipAgainstLong(TrendDown, true, 42, 180) {
		t.Fatal("LONG deve fechar na virada baixista confirmada")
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

	early := AnalyzeForexChart(c1h, c15, c5, now, 0.02, true, profileFor(ProfileAggressive), SideShort, -0.4, false, 20)
	held := AnalyzeForexChart(c1h, c15, c5, now, 0.02, true, profileFor(ProfileAggressive), SideShort, -0.4, false, 180)
	if held.Structure15m != TrendUp || held.RSI15m < 57 {
		t.Fatalf("série de alta deveria confirmar 15m Alta e RSI>=57, 15m=%s rsi=%.1f", held.Structure15m, held.RSI15m)
	}
	if !held.ShouldSell || !strings.Contains(held.SellReason, "Virada de estrutura") {
		t.Fatalf("SHORT aberto deveria fechar na virada: sell=%v reason=%s rsi=%.1f 15m=%s", held.ShouldSell, held.SellReason, held.RSI15m, held.Structure15m)
	}
	if early.ShouldSell && early.RSI15m < 60 && early.SellReason == SellReasonStructureFlipShort {
		t.Fatal("anti-chicote deveria segurar a virada fraca nos primeiros minutos")
	}

	dn1h := makeForexSeriesEndingAt(3600, -0.06, 60, 3600, now, 100000)
	dn15 := makeForexSeriesEndingAt(3600, -0.025, 60, 900, now, 50000)
	dn5 := makeForexSeriesEndingAt(3600, -0.01, 60, 300, now, 20000)
	lastDn := &dn15[len(dn15)-1]
	lastDn.Open = lastDn.Close * 1.002
	lastDn.Close = lastDn.Low * 0.9975
	lastDn.Low = lastDn.Close * 0.9995
	lastDn.Volume = 120000
	dn5[len(dn5)-1].Close = lastDn.Close
	dn5[len(dn5)-1].Open = lastDn.Close * 1.001
	longExit := AnalyzeForexChart(dn1h, dn15, dn5, now, 0.02, true, profileFor(ProfileAggressive), SideLong, -0.4, false, 180)
	if longExit.Structure15m != TrendDown || longExit.RSI15m > 43 {
		t.Fatalf("série de baixa deveria confirmar 15m Baixa e RSI<=43, 15m=%s rsi=%.1f", longExit.Structure15m, longExit.RSI15m)
	}
	if !longExit.ShouldSell || !strings.Contains(longExit.SellReason, "Virada de estrutura") {
		t.Fatalf("LONG aberto deveria fechar na virada baixista: sell=%v reason=%s rsi=%.1f", longExit.ShouldSell, longExit.SellReason, longExit.RSI15m)
	}
}

func TestReversalCautionHierarchy(t *testing.T) {
	if !(hourlyDrag(profileFor(ProfileAggressive), true) < hourlyDrag(profileFor(ProfileMedium), true) &&
		hourlyDrag(profileFor(ProfileMedium), true) < hourlyDrag(profileFor(ProfileConservative), true)) {
		t.Fatal("alívio do 1h deve ser Arriscado > Mediano > Conservador")
	}
	if profileFor(ProfileAggressive).MinBuyScore >= profileFor(ProfileMedium).MinBuyScore ||
		profileFor(ProfileMedium).MinBuyScore >= profileFor(ProfileConservative).MinBuyScore {
		t.Fatal("nota mínima deve preservar Arriscado < Mediano < Conservador")
	}
}
