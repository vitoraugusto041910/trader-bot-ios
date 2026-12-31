package main

import "testing"

func TestRadarScoresDifferByAssetMetrics(t *testing.T) {
	calm := radarMetrics{ATR: 0.6, Momentum: 0.2, Volume: 1.0, RSI: 48, Analysis: 62, Spread: 0.04, Liquidity: 20_000_000, Ready: true}
	wild := radarMetrics{ATR: 3.4, Momentum: 2.1, Volume: 1.8, RSI: 44, Analysis: 71, Spread: 0.12, Liquidity: 4_000_000, Ready: true}
	p1, _, ev1 := scoreRadarMetrics(calm, ProfileMedium)
	p2, _, ev2 := scoreRadarMetrics(wild, ProfileMedium)
	if p1 == p2 || ev1 == ev2 {
		t.Fatalf("scores deveriam diferir: calmo %.2f/%.2f volátil %.2f/%.2f", p1, ev1, p2, ev2)
	}
}

func TestRadarSelectionHonorsMaxOpenAndVenueCap(t *testing.T) {
	rows := []RadarRow{
		{Symbol: "WIF", Venue: "dex", EV: 3.2, Picked: true, Status: "observando", Why: "passou no filtro do perfil"},
		{Symbol: "BONK", Venue: "dex", EV: 2.8, Picked: true, Status: "observando", Why: "passou no filtro do perfil"},
		{Symbol: "SOL", Venue: "dex", EV: 2.4, Picked: true, Status: "observando", Why: "passou no filtro do perfil"},
		{Symbol: "XAUUSD", Venue: "capital", EV: 2.1, Picked: true, Status: "observando", Why: "passou no filtro do perfil"},
		{Symbol: "EURUSD", Venue: "capital", EV: 1.4, Picked: true, Status: "observando", Why: "passou no filtro do perfil"},
		{Symbol: "MEW", Venue: "dex", EV: 0, Picked: false, Status: "filtrado", Why: "sem dados"},
	}
	applyRadarSelection(rows, ProfileMedium)
	picked := 0
	for _, row := range rows {
		if row.Picked {
			picked++
			if row.Status != "escolhido" {
				t.Fatalf("%s escolhido sem status: %+v", row.Symbol, row)
			}
		}
		if row.Symbol == "MEW" && (row.Picked || row.Status != "filtrado" || row.Why != "sem dados") {
			t.Fatalf("sem dados não pode ser escolhido: %+v", row)
		}
	}
	if picked != 2 {
		t.Fatalf("moderado escolhe no máximo 2, veio %d: %+v", picked, rows)
	}
	if rows[0].Symbol != "WIF" || !rows[0].Picked {
		t.Fatalf("maior EV deveria ser escolhido: %+v", rows[0])
	}
}
