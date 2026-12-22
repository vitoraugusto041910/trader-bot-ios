package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestProfileTable(t *testing.T) {
	cons := profileFor(ProfileConservative)
	med := profileFor(ProfileMedium)
	agg := profileFor(ProfileAggressive)

	if cons.SizePct != 15 || med.SizePct != 20 || agg.SizePct != 30 {
		t.Fatalf("sizes: %v %v %v", cons.SizePct, med.SizePct, agg.SizePct)
	}
	if cons.MaxOpen != 1 || med.MaxOpen != 2 || agg.MaxOpen != 3 {
		t.Fatalf("maxOpen: %v %v %v", cons.MaxOpen, med.MaxOpen, agg.MaxOpen)
	}
	if cons.MinBuyScore != 74 || med.MinBuyScore != 65 || agg.MinBuyScore != 56 {
		t.Fatalf("minBuyScore: %v %v %v", cons.MinBuyScore, med.MinBuyScore, agg.MinBuyScore)
	}
	if !approx(agg.MinRR, 0.85) || !approx(med.MinRR, 1.05) || cons.MinRR < 1.20 {
		t.Fatalf("minRR: arriscado=%.2f mediano=%.2f conservador=%.2f", agg.MinRR, med.MinRR, cons.MinRR)
	}
	if !approx(cons.MaxSpreadPct, 0.25) || !approx(med.MaxSpreadPct, 0.30) || !approx(agg.MaxSpreadPct, 0.35) {
		t.Fatalf("spreads: %v %v %v", cons.MaxSpreadPct, med.MaxSpreadPct, agg.MaxSpreadPct)
	}
	if cons.AllowCounterTrend || !med.AllowCounterTrend || !agg.AllowCounterTrend {
		t.Fatalf("counterTrend flags unexpected")
	}
}

func TestProfileSizing(t *testing.T) {
	cons := profileFor(ProfileConservative)
	med := profileFor(ProfileMedium)
	agg := profileFor(ProfileAggressive)

	if !approx(positionSizeUSD(100, 100, cons), 15) {
		t.Fatalf("cons 100 = %v", positionSizeUSD(100, 100, cons))
	}
	if !approx(positionSizeUSD(100, 100, med), 20) {
		t.Fatalf("med 100 = %v", positionSizeUSD(100, 100, med))
	}
	if !approx(positionSizeUSD(100, 100, agg), 30) {
		t.Fatalf("agg 100 = %v", positionSizeUSD(100, 100, agg))
	}
	if !approx(positionSizeUSD(1000, 1000, agg), 300) {
		t.Fatalf("agg 1000 = %v", positionSizeUSD(1000, 1000, agg))
	}
	// Minimum $5 floor
	if !approx(positionSizeUSD(10, 10, cons), 5) {
		t.Fatalf("cons min floor = %v", positionSizeUSD(10, 10, cons))
	}
	// Capped at available cash - fee
	got := positionSizeUSD(100, 12, agg)
	if !approx(got, 12-SolanaFeeUSD) {
		t.Fatalf("capped cash = %v", got)
	}
}

func TestProfileAndV3StateMigration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	// Simulate an old v2.4 state file with legacy mode/strategy fields and no cooldown_until
	legacy := map[string]any{
		"cash_usd":     945.50,
		"starting_usd": 1000.0,
		"universe":     "all",
		"mode":         "fast",
		"strategy":     "Rápido (1m)",
		"profile":      "aggressive",
		"version":      2,
	}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	e := &Engine{
		market:        NewMarketClient(),
		statePath:     path,
		mode:          ChartMode,
		universe:      "all",
		profile:       DefaultProfile,
		cashUSD:       StartingBalance,
		startingUSD:   StartingBalance,
		cooldownUntil: make(map[string]int64),
		pairs:         map[string]*PairSnapshot{},
	}
	e.loadState()

	if e.mode != ChartMode {
		t.Fatalf("expected migrated mode=%s, got %s", ChartMode, e.mode)
	}
	if e.profile != ProfileAggressive {
		t.Fatalf("expected preserved profile=%s, got %s", ProfileAggressive, e.profile)
	}
	if !approx(e.startingUSD, 1000) || !approx(e.cashUSD, 945.50) {
		t.Fatalf("expected preserved balance 1000/945.50, got %v/%v", e.startingUSD, e.cashUSD)
	}

	// Missing/unknown profile defaults to Mediano
	if normalizeProfile("") != ProfileMedium || normalizeProfile("unknown") != ProfileMedium {
		t.Fatalf("normalizeProfile fallback failed")
	}
}

func TestProfileTags(t *testing.T) {
	if profileTag("Gráfico", ProfileConservative) != "Gráfico · Cons." {
		t.Fatalf("bad cons tag")
	}
	if profileTag("Gráfico", ProfileMedium) != "Gráfico · Med." {
		t.Fatalf("bad med tag")
	}
	if profileTag("Manual", ProfileAggressive) != "Manual · Arrisc." {
		t.Fatalf("bad agg tag")
	}
}
