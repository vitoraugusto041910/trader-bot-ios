package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func capitalTestServer(t *testing.T, unauthorizedOnce *atomic.Bool) *httptest.Server {
	t.Helper()
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/session" {
			if r.Header.Get("X-CAP-API-KEY") != "cap-key" {
				http.Error(w, `{"errorCode":"error.invalid.api.key"}`, http.StatusUnauthorized)
				return
			}
			logins.Add(1)
			w.Header().Set("CST", "cst-token")
			w.Header().Set("X-SECURITY-TOKEN", "sec-token")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"accountId":"acc"}`))
			return
		}
		if unauthorizedOnce != nil && unauthorizedOnce.CompareAndSwap(true, false) {
			http.Error(w, `{"errorCode":"error.security.client-token-invalid"}`, http.StatusUnauthorized)
			return
		}
		if r.Header.Get("CST") != "cst-token" || r.Header.Get("X-SECURITY-TOKEN") != "sec-token" {
			http.Error(w, `{"errorCode":"error.security.client-token-invalid"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/accounts":
			_, _ = w.Write([]byte(`{"accounts":[{"accountId":"acc","preferred":true,"currency":"USD","balance":{"balance":255,"deposit":250.5,"available":240.25,"profitLoss":4.5}}]}`))
		case r.URL.Path == "/api/v1/markets/GOLD":
			_, _ = w.Write([]byte(`{"instrument":{"epic":"GOLD","marginFactor":5},"dealingRules":{"minDealSize":{"value":0.1},"minSizeIncrement":{"value":0.1}},"snapshot":{"bid":2640.1,"offer":2640.4,"marketStatus":"TRADEABLE"}}`))
		case r.URL.Path == "/api/v1/positions" && r.Method == http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["epic"] != "GOLD" || (body["direction"] != "BUY" && body["direction"] != "SELL") {
				http.Error(w, `{"errorCode":"error.invalid.deal"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"dealReference":"ref-1"}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/confirms/"):
			_, _ = w.Write([]byte(`{"dealStatus":"ACCEPTED","dealId":"deal-9","reason":"SUCCESS","level":3582.39}`))
		case r.URL.Path == "/api/v1/positions" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"positions":[{"position":{"dealId":"deal-9","direction":"BUY","size":0.1},"market":{"epic":"GOLD"}}]}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/positions/") && r.Method == http.MethodDelete:
			_, _ = w.Write([]byte(`{"dealReference":"close-1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newCapitalTestClient(srv *httptest.Server) *CapitalClient {
	c := NewCapitalClient(CapitalConfig{APIKey: "cap-key", Identifier: "user@mail.com", Password: "pw", Demo: true, Epic: "GOLD"})
	c.BaseURL = srv.URL
	c.HTTPClient = srv.Client()
	return c
}

func TestCapitalSessionAccountsMarketAndOrders(t *testing.T) {
	var once atomic.Bool
	once.Store(true)
	srv := capitalTestServer(t, &once)
	c := newCapitalTestClient(srv)
	ctx := context.Background()

	acc, err := c.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Available != 240.25 || acc.Equity != 255 || acc.Balance != 255 || acc.Currency != "USD" {
		t.Fatalf("conta inesperada: %+v", acc)
	}
	mkt, err := c.Market(ctx, "GOLD")
	if err != nil {
		t.Fatal(err)
	}
	if mkt.MinDealSize != 0.1 || mkt.Leverage != 20 || mkt.MarketStatus != "TRADEABLE" {
		t.Fatalf("mercado inesperado: %+v", mkt)
	}
	size := capitalOrderSize(acc.Available, 5, mkt.Leverage, mkt.Offer, mkt.MinDealSize, mkt.SizeStep)
	if size < 0.1 {
		t.Fatalf("tamanho abaixo do lote mínimo: %v", size)
	}
	ref, err := c.OpenPosition(ctx, "GOLD", SideLong, size, 2600, 2700)
	if err != nil || ref != "ref-1" {
		t.Fatalf("abertura: %v %s", err, ref)
	}
	deal, err := c.Confirm(ctx, ref)
	if err != nil || deal.DealID != "deal-9" {
		t.Fatalf("confirmação: %v %+v", err, deal)
	}
	ref, err = c.OpenPosition(ctx, "GOLD", SideShort, size, 2700, 2600)
	if err != nil || ref != "ref-1" {
		t.Fatalf("short: %v %s", err, ref)
	}
	n, err := c.CloseEpic(ctx, "GOLD")
	if err != nil || n != 1 {
		t.Fatalf("fechamento: %v %d", err, n)
	}
}

func TestCapitalStatusMasksSecretsAndRealMode(t *testing.T) {
	srv := capitalTestServer(t, nil)
	e := &Engine{
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		cashUSD:       1000,
		startingUSD:   1000,
		tradeMode:     TradeModePaper,
		pairs:         map[string]*PairSnapshot{},
		cooldownUntil: map[string]int64{},
		capitalCfg:    normalizeCapitalConfig(CapitalConfig{Demo: true, Epic: "GOLD", MarginPct: 5}),
	}
	st := e.SaveCapitalConfig(CapitalConfig{
		APIKey: "cap-key-secret", Identifier: "user@mail.com", Password: "super-secret",
		Epic: "GOLD", Demo: true, LiveEnabled: true, MarginPct: 5,
	})
	raw, _ := json.Marshal(e.Status())
	if strings.Contains(string(raw), "cap-key-secret") || strings.Contains(string(raw), "super-secret") {
		t.Fatalf("segredo vazou no estado: %s", raw)
	}
	if !st.HasAPIKey || !st.HasPassword || st.APIKeyTail == "" {
		t.Fatalf("status sem máscara: %+v", st)
	}
	e.capitalClient = newCapitalTestClient(srv)
	e.capitalClient.APIKey = "cap-key"
	e.capitalCfg.APIKey = "cap-key"
	e.capitalCfg.Password = "pw"
	if err := e.SetTradeMode(TradeModeReal); err != nil {
		t.Fatal(err)
	}
	if err := e.SetStartingBalance(50); err == nil {
		t.Fatal("Operação Real deveria recusar edição de saldo")
	}
	tested, err := e.TestCapital(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !tested.Connected || tested.MinDealSize != 0.1 || tested.Equity <= 0 {
		t.Fatalf("teste: %+v", tested)
	}

	paper := &Engine{tradeMode: TradeModePaper, capitalCfg: CapitalConfig{APIKey: "cap-key", Identifier: "a", Password: "b", LiveEnabled: true}}
	if paper.capitalExecutesLocked() {
		t.Fatal("Simulação não pode enviar ordem à Capital.com")
	}
	d := deskFromEngine(newTradeModeEngine(t, 12))
	d.real.capitalCfg = CapitalConfig{APIKey: "cap-key", Identifier: "user@mail.com", Password: "pw", Demo: true, LiveEnabled: true, Epic: "GOLD"}
	d.real.capitalClient = newCapitalTestClient(srv)
	if err := d.SetView(TradeModeReal); err != nil {
		t.Fatal(err)
	}
	if d.paper.capitalExecutesLocked() {
		t.Fatal("motor de simulação não executa Capital.com")
	}
}
