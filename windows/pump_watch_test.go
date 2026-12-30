package main

import "testing"

func TestParsePumpQueryAcceptsMintAndURL(t *testing.T) {
	mint := "9BB6NFEcjBCtnNLFko2FqVQBq8HHM13kCyYcdQbgpump"
	got, err := parsePumpQuery(mint)
	if err != nil || got != mint {
		t.Fatalf("mint: %q %v", got, err)
	}
	got, err = parsePumpQuery("https://pump.fun/coin/" + mint)
	if err != nil || got != mint {
		t.Fatalf("url: %q %v", got, err)
	}
	if _, err := parsePumpQuery("wif"); err == nil {
		t.Fatal("nome solto não deve passar")
	}
}

func TestPumpStageAndCurve(t *testing.T) {
	if pumpStageOf("pumpfun", 2000) != "curve" {
		t.Fatal("curva")
	}
	if pumpStageOf("pumpswap", 100) != "graduated" {
		t.Fatal("graduada")
	}
	if curvePct(34500) < 49 || curvePct(34500) > 51 {
		t.Fatalf("curva %.1f", curvePct(34500))
	}
}
