package main

import "testing"

func TestProfileFilterAndRiskScore(t *testing.T) {
	if ok, _ := profileAllows(ProfileConservative, "dex", "memecoins", 200_000, 48, false); ok {
		t.Fatal("conservador não deve aceitar memecoin nova")
	}
	if ok, why := profileAllows(ProfileConservative, "capital", "fx", 1e7, 10000, true); !ok {
		t.Fatalf("conservador deve aceitar FX: %s", why)
	}
	if ok, _ := profileAllows(ProfileConservative, "capital", "crypto", 1e7, 10000, true); ok {
		t.Fatal("conservador não opera CFD de cripto")
	}
	if ok, _ := profileAllows(ProfileMedium, "dex", "memecoins", 600_000, 24*10, false); !ok {
		t.Fatal("moderado deve aceitar mid-cap com 10 dias")
	}
	if ok, _ := profileAllows(ProfileAggressive, "dex", "memecoins", 150_000, 30, false); !ok {
		t.Fatal("agressivo deve aceitar memecoin com 30h e liquidez 150k")
	}
	low := riskScore(0.4, 20_000_000, 0.02, 10000, 5, "safe", 3)
	high := riskScore(8, 80_000, 1.2, 10, 45, "danger", 1)
	if !(high > low) || riskLevelOf(low) != "baixo" || riskLevelOf(high) != "alto" {
		t.Fatalf("risco mal ordenado: baixo=%.1f alto=%.1f", low, high)
	}
	if sizeForRisk(100, 80) >= sizeForRisk(100, 10) {
		t.Fatal("risco maior deve reduzir o tamanho")
	}
	if brazilLeverageCap("crypto", 50, 20) != 20 {
		t.Fatal("cripto CFD deve respeitar teto 20:1")
	}
	if brazilLeverageCap("gold", 200, 5) != 5 {
		t.Fatal("perfil continua limitando o ouro")
	}
}

func TestCapitalResyncKeepsPhantomPosition(t *testing.T) {
	kept := mergeCapitalBook(
		[]Position{
			{ID: "ph", Symbol: "WIF", Venue: "phantom", Route: "Phantom sig"},
			{ID: "old", Symbol: "XAUUSD", Epic: "GOLD", Venue: "capital"},
		},
		[]Position{{ID: "deal-1", Symbol: "XAUUSD", Epic: "GOLD", Venue: "capital"}},
	)
	if len(kept) != 2 {
		t.Fatalf("esperava capital + phantom, got %+v", kept)
	}
	found := false
	for _, p := range kept {
		if p.ID == "ph" && p.Venue == "phantom" {
			found = true
		}
	}
	if !found {
		t.Fatal("resync da Capital apagou a posição Phantom")
	}
}

func TestVenueRouting(t *testing.T) {
	if venueForToken(TokenConfig{Symbol: "WIF", AssetClass: AssetClassSolana}, true) != "phantom" {
		t.Fatal("moeda em real deve ir para Phantom")
	}
	if venueForToken(TokenConfig{Symbol: "EURUSD", AssetClass: AssetClassForex, Epic: "EURUSD"}, true) != "capital" {
		t.Fatal("epic Capital deve ir para Capital.com")
	}
	if venueForToken(TokenConfig{Symbol: "WIF", AssetClass: AssetClassSolana}, false) != "dex" {
		t.Fatal("simulação de moeda fica no livro DEX")
	}
}
