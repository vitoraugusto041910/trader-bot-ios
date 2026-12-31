package main

import "testing"

func TestPumpFiltersDevSellConcentrationAndAge(t *testing.T) {
	base := PumpCoin{Symbol: "MOONX", Name: "Moon X", Stage: "curve", AgeMin: 20, Buyers: 30, VolumeUSD: 20000, Top10Pct: 20, DevPct: 2}
	if ok, why := pumpFilter(base, ProfileAggressive, 15); !ok {
		t.Fatalf("curva saudável deveria passar: %s", why)
	}
	sold := base
	sold.DevSold = true
	if ok, _ := pumpFilter(sold, ProfileAggressive, 15); ok {
		t.Fatal("venda do dev deve rejeitar")
	}
	conc := base
	conc.Top10Pct = 48
	if ok, _ := pumpFilter(conc, ProfileAggressive, 15); ok {
		t.Fatal("concentração alta deve rejeitar")
	}
	young := base
	young.AgeMin = 4
	if ok, _ := pumpFilter(young, ProfileAggressive, 15); ok {
		t.Fatal("idade baixa deve rejeitar")
	}
}

func TestPumpBondingCurveOnlyAggressive(t *testing.T) {
	if ok, _ := pumpProfileAllows(ProfileConservative, "curve"); ok {
		t.Fatal("conservador não opera curva")
	}
	if ok, _ := pumpProfileAllows(ProfileMedium, "curve"); ok {
		t.Fatal("moderado não opera curva")
	}
	if ok, why := pumpProfileAllows(ProfileAggressive, "curve"); !ok {
		t.Fatalf("agressivo deve operar curva: %s", why)
	}
	if ok, _ := pumpProfileAllows(ProfileConservative, "graduated"); ok {
		t.Fatal("conservador não opera pump graduada")
	}
	if ok, why := pumpProfileAllows(ProfileMedium, "graduated"); !ok {
		t.Fatalf("moderado pode ver graduada: %s", why)
	}
}

func TestPumpSimFillChargesFeeAndSlippage(t *testing.T) {
	qty, cost := pumpSimFill(0.03, 0.001, 3)
	if cost != 0.03 || qty <= 0 || qty >= 0.03/0.001 {
		t.Fatalf("fill simulado irreal: qty=%.4f cost=%.4f", qty, cost)
	}
}
