package main

import (
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func newCryptoLevEngine(t *testing.T) *Engine {
	t.Helper()
	fs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(fs.Close)
	m := NewMarketClient()
	m.jupBase = fs.URL
	m.dexBase = fs.URL
	wif, _ := findToken("WIF")
	sol, _ := findToken("SOL")
	return &Engine{
		market:      m,
		statePath:   filepath.Join(t.TempDir(), "state.json"),
		universe:    "all",
		profile:     ProfileMedium,
		cashUSD:     1000,
		startingUSD: 1000,
		pairs: map[string]*PairSnapshot{
			"WIF": {Symbol: "WIF", Mint: wif.Mint, Price: 2},
			"SOL": {Symbol: "SOL", Mint: sol.Mint, Price: 100},
		},
		cooldownUntil: map[string]int64{},
		wakeCh:        make(chan struct{}, 4),
	}
}

func TestCryptoAutoLeverageStaysSpot(t *testing.T) {
	e := newCryptoLevEngine(t)
	tok, _ := findToken("WIF")
	pos, err := e.executeOpen(tok, SideLong, 20, "Gráfico", "auto", 3, 6, 1, 1, 60, 2)
	if err != nil {
		t.Fatal(err)
	}
	if pos.Leverage != 1 || math.Abs(pos.NotionalUSD-20) > 1e-6 {
		t.Fatalf("Auto deve manter 1x: lev=%.0f notional=%.2f", pos.Leverage, pos.NotionalUSD)
	}
	if pos.LiqPrice != 0 {
		t.Fatalf("1x não tem liquidação, got %.4f", pos.LiqPrice)
	}
}

func TestCryptoManualLeverageOpenAndPnL(t *testing.T) {
	e := newCryptoLevEngine(t)
	if err := e.SetForexLeverage(10); err != nil {
		t.Fatal(err)
	}
	for _, sym := range []string{"WIF", "SOL"} {
		tok, _ := findToken(sym)
		spot := e.pairs[sym].Price
		pos, err := e.executeOpen(tok, SideLong, 20, "Gráfico", "10x", 9, 12, 1, 1, 60, spot)
		if err != nil {
			t.Fatalf("%s: %v", sym, err)
		}
		if pos.Leverage != 10 {
			t.Fatalf("%s leverage %.0f", sym, pos.Leverage)
		}
		if math.Abs(pos.NotionalUSD-200) > 1e-6 {
			t.Fatalf("%s notional %.2f", sym, pos.NotionalUSD)
		}
		if pos.LiqPrice <= 0 || pos.LiqPrice >= pos.EntryPrice {
			t.Fatalf("%s liq %.4f entry %.4f", sym, pos.LiqPrice, pos.EntryPrice)
		}
		// Stop de 8% em 10x passa de 0.80/L e deve ser apertado para 0.75/L = 7.5%.
		wantSL := pos.EntryPrice * (1 - 0.075)
		if math.Abs(pos.StopLoss-wantSL) > 0.02 {
			t.Fatalf("%s SL %.4f, esperado ~%.4f", sym, pos.StopLoss, wantSL)
		}
	}
	wif := e.positions[0]
	if wif.Symbol != "WIF" {
		wif = e.positions[1]
	}
	up := wif.EntryPrice * 1.02
	e.updatePositionsMarkLocked(map[string]float64{"WIF": up, "SOL": e.positions[0].EntryPrice})
	var marked Position
	for _, p := range e.positions {
		if p.Symbol == "WIF" {
			marked = p
		}
	}
	want := (up - marked.EntryPrice) * marked.Qty
	if math.Abs(marked.UnrealizedUSD-want) > 0.05 {
		t.Fatalf("PnL alavancado %.4f, esperado %.4f", marked.UnrealizedUSD, want)
	}
}

func TestCryptoLeverageLiquidationCapsLossAtMargin(t *testing.T) {
	e := newCryptoLevEngine(t)
	_ = e.SetForexLeverage(10)
	tok, _ := findToken("WIF")
	pos, err := e.executeOpen(tok, SideLong, 20, "Gráfico", "liq", 3, 6, 1, 1, 60, 2)
	if err != nil {
		t.Fatal(err)
	}
	cashBefore := e.cashUSD
	crash := pos.LiqPrice * 0.5
	e.checkExits(map[string]float64{"WIF": crash})
	if len(e.positions) != 0 {
		t.Fatal("deveria liquidar")
	}
	if len(e.trades) == 0 || e.trades[0].ExitReason != ExitReasonLiquidation {
		t.Fatalf("motivo: %+v", e.trades)
	}
	if e.trades[0].PnLUSD < -pos.CostUSD-1e-6 {
		t.Fatalf("perda %.2f passou da margem %.2f", e.trades[0].PnLUSD, pos.CostUSD)
	}
	if e.cashUSD+1e-6 < cashBefore {
		t.Fatalf("caixa caiu abaixo do saldo após liquidação: %.2f < %.2f", e.cashUSD, cashBefore)
	}
}

func TestCryptoLeverageAutoFallbackAfterManual(t *testing.T) {
	e := newCryptoLevEngine(t)
	_ = e.SetForexLeverage(20)
	_ = e.SetForexLeverage(0)
	tok, _ := findToken("SOL")
	pos, err := e.executeOpen(tok, SideLong, 25, "Manual", "auto", 3, 6, 1, 1, 60, 100)
	if err != nil {
		t.Fatal(err)
	}
	if pos.Leverage != 1 {
		t.Fatalf("voltar para Auto deve abrir moeda em 1x, got %.0f", pos.Leverage)
	}
}
