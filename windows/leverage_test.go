package main

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	for _, v := range []float64{0, 5, 10, 20, 50, 100, 1000} {
		if !validForexLeverageSetting(v) {
			t.Fatalf("%v deveria ser válido", v)
		}
	}
	for _, v := range []float64{1, 2, 3, 25, 75, 200, 500, 1001, -5} {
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
	baseURL, srv, err := startHTTPServer(deskFromEngine(e), 0)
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
	ps := readDeskSim(t, e.statePath)
	if ps.ForexLeverage != 20 {
		t.Fatalf("state.json deve salvar forex_leverage=20, got %v", ps.ForexLeverage)
	}
	e2 := newLevTestEngine(t, ProfileMedium)
	e2.statePath = e.statePath
	d2 := &Desk{view: TradeModePaper, paper: e2, real: newBlankEngine(e2.market, e.statePath, TradeModeReal), statePath: e.statePath}
	e2.desk = d2
	d2.real.desk = d2
	d2.load()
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

// ---------------- v3.3.1: 100x e 1000x ----------------

func TestForexLeverage100And1000Math(t *testing.T) {
	// Liq: 100x -> 0,90%; 1000x -> 0,09%
	for _, c := range []struct {
		lev, frac float64
	}{{100, 0.0090}, {1000, 0.0009}} {
		if got := liquidationPrice(3600, SideLong, c.lev); math.Abs(got-3600*(1-c.frac)) > 1e-9 {
			t.Fatalf("LONG %.0fx liq esperado %.4f, got %.4f", c.lev, 3600*(1-c.frac), got)
		}
		if got := liquidationPrice(3600, SideShort, c.lev); math.Abs(got-3600*(1+c.frac)) > 1e-9 {
			t.Fatalf("SHORT %.0fx liq esperado %.4f, got %.4f", c.lev, 3600*(1+c.frac), got)
		}
	}
	// SL clamp: 100x -> limite 0,80%, aperta para 0,75%; 1000x -> limite 0,08%, aperta para 0,075%
	if got := clampForexSLPct(1.2, 100); math.Abs(got-0.75) > 1e-9 {
		t.Fatalf("clamp 100x: esperado 0.75, got %.5f", got)
	}
	if got := clampForexSLPct(0.7, 100); got != 0.7 {
		t.Fatalf("0.7%% a 100x não deve mudar, got %.5f", got)
	}
	for _, sl := range []float64{0.35, 0.6, 1.2, 1.8} { // inclui o SL mínimo do perfil Forex (0,35%)
		if got := clampForexSLPct(sl, 1000); math.Abs(got-0.075) > 1e-9 {
			t.Fatalf("clamp 1000x de %.2f%%: esperado 0.075, got %.5f", sl, got)
		}
		if clampForexSLPct(sl, 1000) >= LiqMarginFrac/1000*100 {
			t.Fatalf("SL a 1000x precisa ficar antes da liquidação (0.09%%)")
		}
	}
	if got := clampForexSLPct(0.05, 1000); got != 0.05 {
		t.Fatalf("0.05%% a 1000x não deve mudar, got %.5f", got)
	}
	for _, v := range []float64{100, 1000} {
		if normalizeForexLeverageSetting(v) != v {
			t.Fatalf("normalize(%.0f) não deve voltar para Auto", v)
		}
		if got := effectiveForexLeverage(v, profileFor(ProfileConservative)); got != v {
			t.Fatalf("effective %.0f: got %.0f", v, got)
		}
	}
}

func TestForexLeverage100And1000Open(t *testing.T) {
	tok, _ := findToken("XAUUSD")
	for _, c := range []struct {
		lev, slWant, liqFrac float64
	}{{100, 0.75, 0.0090}, {1000, 0.075, 0.0009}} {
		for _, prof := range []string{ProfileConservative, ProfileMedium, ProfileAggressive} {
			for _, side := range []string{SideLong, SideShort} {
				e := newLevTestEngine(t, prof)
				if err := e.SetForexLeverage(c.lev); err != nil {
					t.Fatal(err)
				}
				// SL do perfil (mínimo 0,35%+) maior que o limite -> deve ser apertado pelo clamp
				pos, err := e.executeOpen(tok, side, 300, "Manual · X", "t", 1.2, 2.4, 0.9, 0.45, 60, 3600)
				if err != nil || pos.Leverage != c.lev {
					t.Fatalf("%.0fx %s %s: abrir falhou %+v err=%v", c.lev, prof, side, pos, err)
				}
				slDist := math.Abs(pos.StopLoss/pos.EntryPrice-1) * 100
				if math.Abs(slDist-c.slWant) > 0.002 {
					t.Fatalf("%.0fx %s %s: SL deveria estar a %.3f%%, got %.4f%%", c.lev, prof, side, c.slWant, slDist)
				}
				liqDist := math.Abs(pos.LiqPrice/pos.EntryPrice-1) * 100
				if math.Abs(pos.LiqPrice-liquidationPrice(pos.EntryPrice, side, c.lev)) > 1e-9 || math.Abs(liqDist-c.liqFrac*100) > 1e-6 {
					t.Fatalf("%.0fx %s %s: LIQ incorreta sl=%.4f liq=%.4f (%.4f%%)", c.lev, prof, side, pos.StopLoss, pos.LiqPrice, liqDist)
				}
				if side == SideShort && !(pos.StopLoss < pos.LiqPrice) || side == SideLong && !(pos.StopLoss > pos.LiqPrice) {
					t.Fatalf("%.0fx %s %s: SL deve ficar antes da liquidação: sl=%.4f liq=%.4f", c.lev, prof, side, pos.StopLoss, pos.LiqPrice)
				}
				if math.Abs(pos.NotionalUSD-300*c.lev) > 1e-6 {
					t.Fatalf("%.0fx: notional esperado %.0f, got %.2f", c.lev, 300*c.lev, pos.NotionalUSD)
				}
				st := e.Status()
				if st.ForexLeverage != c.lev || st.ForexLeverageEff != c.lev {
					t.Fatalf("status leverage %.0f: %v / %v", c.lev, st.ForexLeverage, st.ForexLeverageEff)
				}
			}
		}
	}
}

func TestForexLeverage1000StopBeforeLiquidationAndCap(t *testing.T) {
	tok, _ := findToken("XAUUSD")
	for _, side := range []string{SideLong, SideShort} {
		dir := 1.0
		if side == SideShort {
			dir = -1.0
		}
		// Entre SL (0,075%) e LIQ (0,09%): sai por STOP
		e := newLevTestEngine(t, ProfileAggressive)
		_ = e.SetForexLeverage(1000)
		pos, _ := e.executeOpen(tok, side, 300, "Gráfico · Arrisc.", "t", 1.2, 0, 0.9, 0.45, 600, 3600)
		e.checkExits(map[string]float64{"XAUUSD": pos.EntryPrice * (1 - dir*0.00082)})
		if len(e.trades) != 1 || e.trades[0].ExitReason != "STOP" {
			t.Fatalf("%s 1000x: esperado STOP antes da liquidação, trades=%+v", side, e.trades)
		}
		// Gap grande além da liquidação: liquida e a perda fica limitada à margem (300)
		e = newLevTestEngine(t, ProfileAggressive)
		_ = e.SetForexLeverage(1000)
		pos, _ = e.executeOpen(tok, side, 300, "Gráfico · Arrisc.", "t", 1.2, 0, 0.9, 0.45, 600, 3600)
		cashAfterOpen := e.cashUSD
		e.checkExits(map[string]float64{"XAUUSD": pos.EntryPrice * (1 - dir*0.01)})
		if len(e.positions) != 0 || len(e.trades) != 1 || e.trades[0].ExitReason != ExitReasonLiquidation {
			t.Fatalf("%s 1000x: esperava liquidação, pos=%d trades=%+v", side, len(e.positions), e.trades)
		}
		if tr := e.trades[0]; math.Abs(tr.PnLUSD+300) > 1e-9 || tr.ProceedsUSD != 0 {
			t.Fatalf("%s 1000x: perda deve ser limitada a -300, got pnl=%.4f proceeds=%.4f", side, tr.PnLUSD, tr.ProceedsUSD)
		}
		if math.Abs(e.cashUSD-cashAfterOpen) > 1e-9 {
			t.Fatalf("%s 1000x: caixa restante não pode ser drenado", side)
		}
	}
}

func TestForexLeverage100And1000HTTP(t *testing.T) {
	e := newLevTestEngine(t, ProfileMedium)
	baseURL, srv, err := startHTTPServer(deskFromEngine(e), 0)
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
	for _, lv := range []float64{100, 1000} {
		body := fmt.Sprintf(`{"leverage": %.0f}`, lv)
		if code, m := post(body); code != 200 || m["forex_leverage"] != lv || m["forex_leverage_effective"] != lv {
			t.Fatalf("POST %.0f: code=%d body=%v", lv, code, m)
		}
		resp, _ := http.Get(baseURL + "api/mt5/signal")
		var sig MT5SignalPayload
		_ = json.NewDecoder(resp.Body).Decode(&sig)
		resp.Body.Close()
		if sig.Leverage != lv {
			t.Fatalf("MT5 signal deve refletir %.0fx, got %.0f", lv, sig.Leverage)
		}
		ps := readDeskSim(t, e.statePath)
		e2 := newLevTestEngine(t, ProfileMedium)
		e2.statePath = e.statePath
		d2 := &Desk{view: TradeModePaper, paper: e2, real: newBlankEngine(e2.market, e.statePath, TradeModeReal), statePath: e.statePath}
		e2.desk = d2
		d2.real.desk = d2
		d2.load()
		if ps.ForexLeverage != lv || e2.forexLeverage != lv {
			t.Fatalf("%.0fx deve persistir e recarregar, state=%v reload=%v", lv, ps.ForexLeverage, e2.forexLeverage)
		}
	}
	for _, bad := range []string{`{"leverage": 200}`, `{"leverage": 500}`, `{"leverage": 1001}`} {
		if code, _ := post(bad); code != 400 {
			t.Fatalf("POST %s deveria dar 400, got %d", bad, code)
		}
	}
}
