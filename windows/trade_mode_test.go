package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func mexcBalanceServer(t *testing.T, equity float64) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/account/asset/USDT") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true, "code": 0,
				"data": map[string]any{"currency": "USDT", "availableBalance": equity, "equity": equity},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func capitalBalanceServer(t *testing.T, equity float64) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/session" {
			w.Header().Set("CST", "test-cst")
			w.Header().Set("X-SECURITY-TOKEN", "test-security")
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path == "/api/v1/accounts" {
			_ = json.NewEncoder(w).Encode(map[string]any{"accounts": []any{map[string]any{
				"accountId": "test-account", "preferred": true, "currency": "USD",
				"balance": map[string]any{"balance": equity, "deposit": equity, "available": equity, "profitLoss": 0},
			}}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
}

func newTradeModeEngine(t *testing.T, equity float64) *Engine {
	t.Helper()
	srv := mexcBalanceServer(t, equity)
	capServer := capitalBalanceServer(t, equity)
	t.Cleanup(capServer.Close)
	capCfg := normalizeCapitalConfig(CapitalConfig{APIKey: "cap-key", Identifier: "user@example.com", Password: "password", Demo: true, LiveEnabled: true, Epic: "GOLD"})
	capClient := NewCapitalClient(capCfg)
	capClient.BaseURL = capServer.URL
	capClient.HTTPClient = capServer.Client()
	return &Engine{
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		cashUSD:       1000,
		startingUSD:   1000,
		tradeMode:     TradeModePaper,
		mexcCfg:       normalizeMEXCConfig(MEXCConfig{APIKey: "key", SecretKey: "secret"}),
		mexcClient:    &MEXCClient{BaseURL: srv.URL, HTTPClient: srv.Client(), APIKey: "key", SecretKey: "secret"},
		capitalCfg:    capCfg,
		capitalClient: capClient,
		pairs:         map[string]*PairSnapshot{},
		cooldownUntil: map[string]int64{},
		wakeCh:        make(chan struct{}, 4),
	}
}

func TestTradeModeRejectsMEXCOnlyCredentials(t *testing.T) {
	e := &Engine{tradeMode: TradeModePaper, mexcCfg: normalizeMEXCConfig(MEXCConfig{APIKey: "legacy-key", SecretKey: "legacy-secret"}), statePath: filepath.Join(t.TempDir(), "state.json")}
	if err := e.SetTradeMode(TradeModeReal); err == nil || !strings.Contains(err.Error(), "Capital.com") {
		t.Fatalf("sem chaves deveria recusar Operação Real: %v", err)
	}
	if e.tradeMode != TradeModePaper || e.mexcCfg.LiveEnabled {
		t.Fatal("sem chaves o modo deve continuar em Simulação")
	}
}

func TestTradeModeSwitchAndRealBalance(t *testing.T) {
	e := newTradeModeEngine(t, 8.66)
	if err := e.SetTradeMode(TradeModeReal); err != nil {
		t.Fatal(err)
	}
	st := e.Status()
	if st.TradeMode != TradeModeReal || !st.Capital.LiveEnabled || st.MEXC.LiveEnabled {
		t.Fatalf("modo real não ligou execução MEXC: %+v", st)
	}
	if st.RealEquityUSD != 8.66 || st.RealStartingUSD != 8.66 || st.RealPnLUSD != 0 {
		t.Fatalf("saldo real: equity=%.2f start=%.2f pnl=%.2f", st.RealEquityUSD, st.RealStartingUSD, st.RealPnLUSD)
	}
	if !st.Capital.Connected || st.Capital.Available != 8.66 || st.Capital.Equity != 8.66 {
		t.Fatalf("cartão MEXC deveria mostrar o saldo ao vivo: %+v", st.MEXC)
	}
	e.noteRealEquityLocked(10.16)
	st = e.Status()
	if st.RealPnLUSD < 1.49 || st.RealPnLUSD > 1.51 {
		t.Fatalf("PnL real esperado +1.50, veio %.2f", st.RealPnLUSD)
	}
	if err := e.SetTradeMode(TradeModePaper); err != nil {
		t.Fatal(err)
	}
	st = e.Status()
	if st.TradeMode != TradeModePaper || st.MEXC.LiveEnabled || e.capitalExecutesLocked() {
		t.Fatal("voltar para Simulação deve desligar execução real")
	}
}

func TestRealModeRejectsBalanceEdits(t *testing.T) {
	e := newTradeModeEngine(t, 12)
	baseURL, srv, err := startHTTPServer(deskFromEngine(e), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	post := func(path, body string) (int, map[string]any) {
		resp, err := http.Post(baseURL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}
	if code, _ := post("api/balance", `{"starting_usd": 250}`); code != 200 {
		t.Fatalf("simulação deve aceitar edição de saldo, code=%d", code)
	}
	if code, body := post("api/trade-mode", `{"mode":"real"}`); code != 200 {
		t.Fatalf("troca para real: %d %v", code, body)
	}
	if code, body := post("api/balance", `{"starting_usd": 300}`); code != 403 {
		t.Fatalf("real deve recusar edição, code=%d body=%v", code, body)
	}
	if code, body := post("api/reset", `{}`); code != 403 {
		t.Fatalf("real deve recusar reset, code=%d body=%v", code, body)
	}
	if code, _ := post("api/trade-mode", `{"mode":"paper"}`); code != 200 {
		t.Fatal("voltar para paper")
	}
	if code, _ := post("api/balance", `{"starting_usd": 180}`); code != 200 {
		t.Fatal("simulação deve voltar a aceitar edição")
	}
}
