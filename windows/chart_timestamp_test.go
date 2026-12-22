package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestStatusChartCandlesKeepUnixTimestamps(t *testing.T) {
	tok, ok := findToken("WIF")
	if !ok {
		t.Fatal("WIF ausente")
	}
	e := &Engine{
		statePath: filepath.Join(t.TempDir(), "state.json"),
		universe:  "memecoins",
		profile:   ProfileMedium,
		pairs: map[string]*PairSnapshot{
			"WIF": {
				Symbol: "WIF",
				Mint:   tok.Mint,
				Candles: []Candle{
					{TS: 1766430000, Open: 1.1, High: 1.2, Low: 1.0, Close: 1.15, Volume: 10},
					{TS: 1766430900, Open: 1.15, High: 1.18, Low: 1.12, Close: 1.16, Volume: 12},
				},
			},
		},
		cooldownUntil: map[string]int64{},
	}
	st := e.Status()
	var found *PairSnapshot
	for i := range st.Pairs {
		if st.Pairs[i].Symbol == "WIF" {
			found = &st.Pairs[i]
			break
		}
	}
	if found == nil || len(found.Candles) != 2 {
		t.Fatalf("velas do gráfico ausentes: %+v", st.Pairs)
	}
	if found.Candles[0].TS != 1766430000 || found.Candles[1].TS != 1766430900 {
		t.Fatalf("timestamps do gráfico: %+v", found.Candles)
	}
	raw, err := json.Marshal(found.Candles[1])
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["ts"] != float64(1766430900) {
		t.Fatalf("JSON da vela sem ts real: %s", raw)
	}
}
