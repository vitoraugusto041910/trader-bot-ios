package main

import "testing"

func TestRescoreRadarFromPairsUsesLiveMetrics(t *testing.T) {
	candles := make([]Candle, 20)
	for i := range candles {
		candles[i] = Candle{TS: int64(i * 900), Open: 1, High: 1.05, Low: 0.97, Close: 1.02, Volume: 100}
	}
	e := &Engine{
		profile: ProfileMedium,
		pairs: map[string]*PairSnapshot{
			"WIF": {Symbol: "WIF", Price: 0.11, Candles: candles, RSI: 31, Analysis: &ChartAnalysis{Score: 44, RSI15m: 31, ATR15mPct: 2.4, VolRatio: 1.3, Trend1h: "Baixa"}},
			"SOL": {Symbol: "SOL", Price: 140, Candles: candles, RSI: 55, Analysis: &ChartAnalysis{Score: 70, RSI15m: 55, ATR15mPct: 0.8, VolRatio: 1.1, Trend1h: "Alta"}},
		},
		radar: []RadarRow{
			{Symbol: "WIF", Venue: "dex", Category: "memecoins", Liquidity: 8_000_000, AgeHours: 9000, Picked: true},
			{Symbol: "SOL", Venue: "dex", Category: "majors", Liquidity: 20_000_000, AgeHours: 9000, Picked: true},
		},
	}
	e.rescoreRadarFromPairs()
	if e.radar[0].Why == "sem dados" || e.radar[1].Why == "sem dados" {
		t.Fatalf("pares com velas não podem ficar sem dados: %+v", e.radar)
	}
	if e.radar[0].Potential == e.radar[1].Potential || e.radar[0].EV == e.radar[1].EV {
		t.Fatalf("scores iguais: %+v", e.radar)
	}
}
