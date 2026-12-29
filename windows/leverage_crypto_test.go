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
		if pos.Leverage != 1 {
			t.Fatalf("%s deve abrir em 1x mesmo com seletor 10x, leverage %.0f", sym, pos.Leverage)
		}
		if math.Abs(pos.NotionalUSD-20) > 1e-6 {
			t.Fatalf("%s notional %.2f", sym, pos.NotionalUSD)
		}
		if pos.LiqPrice != 0 {
			t.Fatalf("%s spot não tem liquidação, got %.4f", sym, pos.LiqPrice)
		}
		wantSL := pos.EntryPrice * (1 - 0.09)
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
	if pos.Leverage != 1 || pos.LiqPrice != 0 {
		t.Fatalf("moeda deve ficar 1x sem liquidação: lev=%.0f liq=%.4f", pos.Leverage, pos.LiqPrice)
	}
	crash := pos.EntryPrice * 0.5
	if isLiquidated(*pos, crash) {
		t.Fatal("posição spot não pode ser liquidada")
	}
	e.checkExits(map[string]float64{"WIF": crash})
	if len(e.positions) != 0 {
		t.Fatal("o stop deve fechar a moeda no crash")
	}
	if len(e.trades) == 0 || e.trades[0].ExitReason == ExitReasonLiquidation {
		t.Fatalf("moeda não pode sair por liquidação: %+v", e.trades)
	}
}

func TestLoadedCoinLeverageConvertsAndNeverLiquidates(t *testing.T) {
	e := newCryptoLevEngine(t)
	e.applyPersistedState(PersistedState{
		Version: StateVersion, CashUSD: 80, StartingUSD: 100,
		Positions: []Position{{
			ID: "pos-wif", Symbol: "WIF", Side: SideLong, AssetClass: AssetClassSolana,
			Leverage: 10, CostUSD: 20, EntryPrice: 2, Qty: 100, NotionalUSD: 200,
			CurrentPrice: 2, PeakPrice: 2, StopLoss: 1.2, LiqPrice: 1.82,
		}},
	})
	if len(e.positions) != 1 {
		t.Fatalf("posição não carregou: %+v", e.positions)
	}
	pos := e.positions[0]
	if pos.Leverage != 1 || pos.LiqPrice != 0 {
		t.Fatalf("load deve converter moeda para 1x: %+v", pos)
	}
	if math.Abs(pos.Qty-10) > 1e-9 || math.Abs(pos.CostUSD-20) > 1e-9 {
		t.Fatalf("qty deve voltar a cost/entry e cost fica: qty=%.4f cost=%.2f", pos.Qty, pos.CostUSD)
	}
	if isLiquidated(pos, 0.2) {
		t.Fatal("moeda convertida não pode liquidar")
	}
	e.checkExits(map[string]float64{"WIF": 0.2})
	if len(e.trades) == 0 || e.trades[0].ExitReason == ExitReasonLiquidation {
		t.Fatalf("saída de moeda não pode ser liquidação: %+v", e.trades)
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
