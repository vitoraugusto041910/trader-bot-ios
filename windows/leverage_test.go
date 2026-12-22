package main

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func newLevTestEngine(t *testing.T, profile string) *Engine {
	m := NewMarketClient()
	// Sem rede: servidor local que responde 404 na hora -> cotações Forex usam o preço de fallback (determinístico).
	fs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	t.Cleanup(fs.Close)
	m.okxBase, m.krakenBase, m.swissquoteBase = fs.URL, fs.URL, fs.URL
	return &Engine{
		market:        m,
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		universe:      "forex",
		mode:          ChartMode,
		profile:       profile,
		cashUSD:       1000.0,
		startingUSD:   1000.0,
		pairs:         map[string]*PairSnapshot{"XAUUSD": {Symbol: "XAUUSD", AssetClass: AssetClassForex, Price: 3600.0}},
		cooldownUntil: make(map[string]int64),
		wakeCh:        make(chan struct{}, 4),
	}
}

func TestForexLeverageMath(t *testing.T) {
	if got := liquidationPrice(3600, SideLong, 50); math.Abs(got-3600*0.982) > 1e-9 {
		t.Fatalf("LONG 50x liq esperado %.4f, got %.4f", 3600*0.982, got)
	}
	if got := liquidationPrice(3600, SideShort, 20); math.Abs(got-3600*1.045) > 1e-9 {
		t.Fatalf("SHORT 20x liq esperado %.4f, got %.4f", 3600*1.045, got)
	}
	if liquidationPrice(3600, SideLong, 1) != 0 {
		t.Fatalf("spot 1x não deve ter liquidação")
	}
	// SL clamp: 50x -> limite 1.6%, aperta para 1.5%; 1.2% fica como está; 5x -> limite 16%
	if got := clampForexSLPct(1.8, 50); math.Abs(got-1.5) > 1e-9 {
		t.Fatalf("clamp 50x: esperado 1.5, got %.4f", got)
	}
	if got := clampForexSLPct(1.2, 50); got != 1.2 {
		t.Fatalf("1.2%% a 50x não deve mudar, got %.4f", got)
	}
	if got := clampForexSLPct(1.8, 5); got != 1.8 {
		t.Fatalf("1.8%% a 5x não deve mudar, got %.4f", got)
	}
	for _, v := range []float64{0, 5, 10, 20, 50} {
		if !validForexLeverageSetting(v) {
			t.Fatalf("%v deveria ser válido", v)
		}
	}
	for _, v := range []float64{1, 2, 3, 25, 100, -5} {
		if validForexLeverageSetting(v) {
			t.Fatalf("%v deveria ser inválido", v)
		}
	}
}

func TestForexLeverageOpenKeepsOldPositions(t *testing.T) {
	e := newLevTestEngine(t, ProfileAggressive) // Auto = 5x
	tok, _ := findToken("XAUUSD")
	p1, err := e.executeOpen(tok, SideLong, 300, "Manual · Arrisc.", "t", 1.2, 2.4, 0.9, 0.45, 60, 3600)
	if err != nil || p1.Leverage != 5 {
		t.Fatalf("Auto Arriscado deve abrir 5x, got %+v err=%v", p1, err)
	}
	if err := e.SetForexLeverage(50); err != nil {
		t.Fatal(err)
	}
	p2, err := e.executeOpen(tok, SideShort, 300, "Manual · Arrisc.", "t", 1.8, 0, 0.9, 0.45, 60, 3600)
	if err != nil || p2.Leverage != 50 {
		t.Fatalf("nova posição deve usar 50x, got %+v err=%v", p2, err)
	}
	if e.positions[0].Leverage != 5 {
		t.Fatalf("posição antiga deve manter 5x, got %.0f", e.positions[0].Leverage)
	}
	// SL a 50x: 1.8% > 1.6% -> apertado para 1.5%, dentro da liquidação (1.8%)
	slDist := (p2.StopLoss/p2.EntryPrice - 1) * 100
	if math.Abs(slDist-1.5) > 0.02 {
		t.Fatalf("SL SHORT 50x deveria estar a ~1.5%%, got %.3f%%", slDist)
	}
	if !(p2.StopLoss < p2.LiqPrice) || math.Abs(p2.LiqPrice-p2.EntryPrice*1.018) > 1e-6 {
		t.Fatalf("SL deve ficar dentro da liquidação: sl=%.2f liq=%.2f", p2.StopLoss, p2.LiqPrice)
	}
	if math.Abs(p2.NotionalUSD-15000) > 1e-6 {
		t.Fatalf("notional 300*50 esperado 15000, got %.2f", p2.NotionalUSD)
	}
	st := e.Status()
	if st.ForexLeverage != 50 || st.ForexLeverageEff != 50 {
		t.Fatalf("status leverage: %+v", st)
	}
}

func TestForexLiquidationCapsLossAtIsolatedMargin(t *testing.T) {
	for _, side := range []string{SideLong, SideShort} {
		e := newLevTestEngine(t, ProfileAggressive)
		if err := e.SetForexLeverage(50); err != nil {
			t.Fatal(err)
		}
		tok, _ := findToken("XAUUSD")
		pos, err := e.executeOpen(tok, side, 300, "Gráfico · Arrisc.", "t", 1.2, 0, 0.9, 0.45, 600, 3600)
		if err != nil {
			t.Fatal(err)
		}
		cashAfterOpen := e.cashUSD
		// Gap grande além da liquidação (LONG cai 5%, SHORT sobe 5%)
		gap := pos.EntryPrice * 0.95
		if side == SideShort {
			gap = pos.EntryPrice * 1.05
		}
		e.checkExits(map[string]float64{"XAUUSD": gap})
		if len(e.positions) != 0 || len(e.trades) != 1 {
			t.Fatalf("%s: esperava posição liquidada, pos=%d trades=%d", side, len(e.positions), len(e.trades))
		}
		tr := e.trades[0]
		if tr.ExitReason != ExitReasonLiquidation {
			t.Fatalf("%s: motivo esperado %q, got %q", side, ExitReasonLiquidation, tr.ExitReason)
		}
		if math.Abs(tr.PnLUSD+300) > 1e-9 || tr.ProceedsUSD != 0 {
			t.Fatalf("%s: perda deve ser limitada a -300 (margem), got pnl=%.4f proceeds=%.4f", side, tr.PnLUSD, tr.ProceedsUSD)
		}
		if math.Abs(e.cashUSD-cashAfterOpen) > 1e-9 {
			t.Fatalf("%s: caixa restante não pode ser drenado: antes %.2f depois %.2f", side, cashAfterOpen, e.cashUSD)
		}
		if e.cooldownUntil["XAUUSD"] == 0 {
			t.Fatalf("%s: liquidação automática deve ativar cooldown", side)
		}
	}
}

func TestForexStopLossFiresBeforeLiquidation(t *testing.T) {
	e := newLevTestEngine(t, ProfileAggressive)
	_ = e.SetForexLeverage(50)
	tok, _ := findToken("XAUUSD")
	pos, _ := e.executeOpen(tok, SideLong, 300, "Gráfico · Arrisc.", "t", 1.8, 0, 0.9, 0.45, 600, 3600)
	// preço entre SL (≈ -1.5%) e LIQ (-1.8%): deve sair por STOP
	px := pos.EntryPrice * (1 - 0.0165)
	e.checkExits(map[string]float64{"XAUUSD": px})
	if len(e.trades) != 1 || e.trades[0].ExitReason != "STOP" {
		t.Fatalf("esperado STOP antes da liquidação, trades=%+v", e.trades)
	}
}

func TestForexLeverageHTTPAndPersistence(t *testing.T) {
	e := newLevTestEngine(t, ProfileMedium)
	baseURL, srv, err := startHTTPServer(e, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	post := func(body string) (int, map[string]any) {
		resp, err := http.Post(baseURL+"api/leverage", "application/json", bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}
	if code, m := post(`{"leverage": 20}`); code != 200 || m["forex_leverage"] != 20.0 || m["forex_leverage_effective"] != 20.0 {
		t.Fatalf("POST 20: code=%d body=%v", code, m)
	}
	for _, bad := range []string{`{"leverage": 25}`, `{"leverage": 3}`, `{"leverage": -1}`, `{}`, `nope`} {
		if code, _ := post(bad); code != 400 {
			t.Fatalf("POST %s deveria dar 400, got %d", bad, code)
		}
	}
	resp, err := http.Get(baseURL + "api/leverage")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Fatalf("GET /api/leverage deveria dar 405, got %d", resp.StatusCode)
	}
	for _, path := range []string{"api/state", "api/status"} {
		resp, err := http.Get(baseURL + path)
		if err != nil {
			t.Fatal(err)
		}
		var st StatusResponse
		_ = json.NewDecoder(resp.Body).Decode(&st)
		resp.Body.Close()
		if st.ForexLeverage != 20 || st.ForexLeverageEff != 20 {
			t.Fatalf("GET /%s: leverage=%v eff=%v", path, st.ForexLeverage, st.ForexLeverageEff)
		}
	}
	resp, _ = http.Get(baseURL + "api/mt5/signal")
	var sig MT5SignalPayload
	_ = json.NewDecoder(resp.Body).Decode(&sig)
	resp.Body.Close()
	if sig.Leverage != 20 {
		t.Fatalf("MT5 signal deve refletir 20x, got %.0f", sig.Leverage)
	}
	// Persistência
	data, _ := os.ReadFile(e.statePath)
	var ps PersistedState
	_ = json.Unmarshal(data, &ps)
	if ps.ForexLeverage != 20 {
		t.Fatalf("state.json deve salvar forex_leverage=20, got %v", ps.ForexLeverage)
	}
	e2 := newLevTestEngine(t, ProfileMedium)
	e2.statePath = e.statePath
	e2.loadState()
	if e2.forexLeverage != 20 {
		t.Fatalf("reload deve manter 20x, got %v", e2.forexLeverage)
	}
	// Auto volta ao padrão do perfil (Mediano 3x)
	if code, m := post(`{"leverage": 0}`); code != 200 || m["forex_leverage"] != 0.0 || m["forex_leverage_effective"] != 3.0 {
		t.Fatalf("POST Auto: code=%d body=%v", code, m)
	}
}

func TestForexLeverageLegacyStateDefaultsAuto(t *testing.T) {
	e := newLevTestEngine(t, ProfileConservative)
	legacy := `{"cash_usd": 900, "starting_usd": 1000, "universe": "forex", "profile": "conservative", "version": 4, "positions": []}`
	if err := os.WriteFile(e.statePath, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	e.loadState()
	st := e.Status()
	if st.ForexLeverage != 0 || st.ForexLeverageEff != 2 || st.CashUSD != 900 {
		t.Fatalf("estado antigo deve carregar Auto (2x no Conservador), got lev=%v eff=%v cash=%v", st.ForexLeverage, st.ForexLeverageEff, st.CashUSD)
	}
}
