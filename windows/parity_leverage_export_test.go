package main

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// Exporta cenários de alavancagem/liquidação do motor Go para comparar com o motor JS do iPhone.
func TestParityLeverageExport(t *testing.T) {
	outPath := os.Getenv("PARITY_OUT")
	if outPath == "" {
		t.Skip("PARITY_OUT não definido")
	}
	type row struct {
		Kind string         `json:"kind"`
		In   map[string]any `json:"in"`
		Out  map[string]any `json:"out"`
	}
	var rows []row
	entries := []float64{3600, 3575.09, 4321.55, 1999.99}
	levs := []float64{2, 3, 5, 10, 20, 50, 100, 1000}
	for _, en := range entries {
		for _, lv := range levs {
			for _, side := range []string{SideLong, SideShort} {
				rows = append(rows, row{"liq", map[string]any{"entry": en, "lev": lv, "side": side},
					map[string]any{"liq": liquidationPrice(en, side, lv)}})
				for _, sl := range []float64{0.3, 0.9, 1.2, 1.5, 1.6, 1.61, 1.8, 3.0, 4.5, 16.0, 16.01} {
					rows = append(rows, row{"clamp", map[string]any{"sl": sl, "lev": lv}, map[string]any{"sl": clampForexSLPct(sl, lv)}})
				}
			}
		}
	}
	tok, _ := findToken("XAUUSD")
	for _, prof := range []string{ProfileConservative, ProfileMedium, ProfileAggressive} {
		for _, setting := range []float64{0, 5, 10, 20, 50, 100, 1000} {
			for _, side := range []string{SideLong, SideShort} {
				for _, sl := range []float64{0.5, 1.2, 1.8, 3.0} {
					e := newLevTestEngine(t, prof)
					e.cashUSD = 100000
					_ = e.SetForexLeverage(setting)
					pos, err := e.executeOpen(tok, side, 300, "Gráfico · X", "t", sl, sl*2, 0.9, 0.45, 600, 3600)
					if err != nil {
						t.Fatal(err)
					}
					open := map[string]any{"lev": pos.Leverage, "entry": pos.EntryPrice, "sl": pos.StopLoss, "tp": pos.TakeProfit,
						"liq": pos.LiqPrice, "qty": pos.Qty, "notional": pos.NotionalUSD, "cash": e.cashUSD}
					rows = append(rows, row{"open", map[string]any{"profile": prof, "setting": setting, "side": side, "sl": sl}, open})
					// monitorar preços em volta de SL e LIQ
					dir := 1.0
					if side == SideShort {
						dir = -1.0
					}
					for _, mv := range []float64{0.005, 0.010, 0.0145, 0.0155, 0.0165, 0.0175, 0.0185, 0.020, 0.030, 0.045, 0.046, 0.09, 0.2, 0.31, 0.45, 0.46} {
						px := math.Round(pos.EntryPrice*(1-dir*mv)*100) / 100
						e2 := newLevTestEngine(t, prof)
						cp := *pos
						e2.positions = []Position{cp}
						e2.cashUSD = e.cashUSD
						e2.checkExits(map[string]float64{"XAUUSD": px})
						res := map[string]any{"open_positions": len(e2.positions), "cash": e2.cashUSD}
						if len(e2.trades) > 0 {
							tr := e2.trades[0]
							res["reason"] = tr.ExitReason
							res["pnl"] = tr.PnLUSD
							res["proceeds"] = tr.ProceedsUSD
							res["exit"] = tr.ExitPrice
						}
						rows = append(rows, row{"exit", map[string]any{"profile": prof, "setting": setting, "side": side, "sl": sl, "px": px,
							"pos": map[string]any{"entry": pos.EntryPrice, "lev": pos.Leverage, "sl_price": pos.StopLoss, "tp": pos.TakeProfit, "cost": pos.CostUSD, "qty": pos.Qty}}, res})
					}
				}
			}
		}
	}
	b, _ := json.Marshal(rows)
	if err := os.WriteFile(outPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("parity rows: %d", len(rows))
}
