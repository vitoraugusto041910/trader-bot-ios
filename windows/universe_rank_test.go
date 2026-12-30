package main

import "testing"

func TestAggressiveRanksHigherPotentialThanConservative(t *testing.T) {
	safeEV := expectedValue(1.2, 22, 0.05, 70, ProfileConservative)
	riskyEV := expectedValue(6.5, 70, 0.3, 62, ProfileConservative)
	if !(safeEV > riskyEV) {
		t.Fatalf("conservador deve preferir o candidato de risco baixo: seguro=%.2f arriscado=%.2f", safeEV, riskyEV)
	}
	aggSafe := expectedValue(1.2, 22, 0.05, 70, ProfileAggressive)
	aggRisky := expectedValue(6.5, 70, 0.3, 62, ProfileAggressive)
	if !(aggRisky > aggSafe) {
		t.Fatalf("agressivo deve favorecer potencial alto: seguro=%.2f arriscado=%.2f", aggSafe, aggRisky)
	}
	if _, ok, _ := scoreCandidate(6.5, 70, 0.3, 62, ProfileConservative); ok {
		t.Fatal("conservador deve recusar risco acima do teto")
	}
	if _, ok, why := scoreCandidate(6.5, 70, 0.3, 62, ProfileAggressive); !ok {
		t.Fatalf("agressivo deve aceitar potencial alto com risco dentro do teto: %s", why)
	}
}

func TestTodosScanIncludesCapitalDexAndPhantom(t *testing.T) {
	e := &Engine{universe: "all", pairs: map[string]*PairSnapshot{}, radar: []RadarRow{
		{Symbol: "XAUUSD", Venue: "capital", Picked: true, EV: 2},
		{Symbol: "EURUSD", Venue: "capital", Picked: true, EV: 1.5},
		{Symbol: "WIF", Venue: "dex", Picked: true, EV: 1.2},
		{Symbol: "BONK2", Venue: "phantom", Picked: true, EV: 1.1},
	}}
	e.dynTokens = []TokenConfig{{Symbol: "BONK2", Mint: "mint", Pool: "pool", Group: "memecoins", AssetClass: AssetClassSolana, Venue: "phantom"}}
	toks := e.radarTokensLocked()
	have := map[string]bool{}
	for _, tok := range toks {
		have[tok.Symbol] = true
	}
	for _, sym := range []string{"XAUUSD", "EURUSD", "WIF", "SOL", "BONK2"} {
		if !have[sym] {
			t.Fatalf("Todos não incluiu %s: %+v", sym, have)
		}
	}
}

func TestXAUUSDUniverseStaysGoldOnly(t *testing.T) {
	toks := tokensForUniverse("forex")
	if len(toks) != 1 || toks[0].Symbol != "XAUUSD" {
		t.Fatalf("universo XAUUSD mudou: %+v", toks)
	}
	all := tokensForUniverse("all")
	gold := false
	for _, tok := range all {
		if tok.Symbol == "XAUUSD" {
			gold = true
		}
	}
	if !gold {
		t.Fatal("Todos precisa incluir XAUUSD")
	}
}
