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

func newTestEngine(t *testing.T) *Engine {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	return &Engine{
		market: NewMarketClient(), statePath: path, mode: "dual", universe: "all", profile: DefaultProfile,
		cashUSD: StartingBalance, startingUSD: StartingBalance, pairs: map[string]*PairSnapshot{},
	}
}

func TestValidateStartingUSD(t *testing.T) {
	ok := map[float64]float64{10: 10, 50: 50, 100: 100, 1500.50: 1500.50, 1000000: 1000000, 250.004: 250, 99.999: 100}
	for in, want := range ok {
		got, err := validateStartingUSD(in)
		if err != nil || !approx(got, want) {
			t.Errorf("validate(%v) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []float64{0, -5, 9.99, 9.994, 1000000.01, 5e6, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := validateStartingUSD(in); err == nil {
			t.Errorf("validate(%v) should fail", in)
		}
	}
}

func TestSetStartingBalanceAndResetKeepsIt(t *testing.T) {
	e := newTestEngine(t)
	e.positions = []Position{{ID: "p1", Symbol: "WIF"}}
	e.trades = []TradeRecord{{ID: "t1"}}
	e.counters = Counters{Trades: 3}
	if err := e.SetStartingBalance(1500.50); err != nil {
		t.Fatal(err)
	}
	st := e.Status()
	if !approx(st.StartingUSD, 1500.50) || !approx(st.CashUSD, 1500.50) || !approx(st.EquityUSD, 1500.50) ||
		len(st.Positions) != 0 || len(st.Trades) != 0 || st.Counters.Trades != 0 || !approx(st.Multiple, 1) || !approx(st.TotalPnLUSD, 0) {
		t.Fatalf("after set: %+v", st)
	}
	if st.Banner.Text != "Saldo fictício definido: $1500.50 · simulação reiniciada" {
		t.Fatalf("banner: %s", st.Banner.Text)
	}
	// simulate losses, then plain reset -> back to custom starting, not $100
	e.mu.Lock()
	e.cashUSD = 1400
	e.mu.Unlock()
	st = e.Status()
	if !approx(st.TotalPnLUSD, -100.50) || math.Abs(st.Multiple-1400/1500.50) > 1e-9 {
		t.Fatalf("pnl/multiple: pnl=%v mult=%v", st.TotalPnLUSD, st.Multiple)
	}
	e.Reset()
	st = e.Status()
	if !approx(st.StartingUSD, 1500.50) || !approx(st.CashUSD, 1500.50) {
		t.Fatalf("reset must keep custom starting: start=%v cash=%v", st.StartingUSD, st.CashUSD)
	}
	if st.Banner.Text != "Saldo resetado para $1500.50 · pronto para simular" || st.Feed[0].Value != "$1500.50" {
		t.Fatalf("reset messages: %q / %q", st.Banner.Text, st.Feed[0].Value)
	}
	// invalid value rejected and state untouched
	if err := e.SetStartingBalance(5); err == nil {
		t.Fatal("5 should be rejected")
	}
	if err := e.SetStartingBalance(2_000_000); err == nil {
		t.Fatal("2M should be rejected")
	}
	if st = e.Status(); !approx(st.StartingUSD, 1500.50) {
		t.Fatalf("invalid set changed state: %v", st.StartingUSD)
	}
}

func TestStartingBalancePersistence(t *testing.T) {
	e := newTestEngine(t)
	if err := e.SetStartingBalance(500); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.cashUSD = 480
	e.saveStateLocked()
	e.mu.Unlock()
	data, _ := os.ReadFile(e.statePath)
	var ps PersistedState
	_ = json.Unmarshal(data, &ps)
	if !approx(ps.StartingUSD, 500) {
		t.Fatalf("starting_usd not persisted: %v", ps.StartingUSD)
	}
	e2 := &Engine{statePath: e.statePath, cashUSD: StartingBalance, startingUSD: StartingBalance, pairs: map[string]*PairSnapshot{}}
	e2.loadState()
	if st := e2.Status(); !approx(st.StartingUSD, 500) || !approx(st.CashUSD, 480) || !approx(st.TotalPnLUSD, -20) {
		t.Fatalf("reload: start=%v cash=%v pnl=%v", st.StartingUSD, st.CashUSD, st.TotalPnLUSD)
	}
	e2.Reset()
	if st := e2.Status(); !approx(st.CashUSD, 500) {
		t.Fatalf("reset after reload: %v", st.CashUSD)
	}

	// saved states missing starting_usd (or invalid) -> default $100
	for _, body := range []string{`{"cash_usd":90,"universe":"all","mode":"dual","version":2}`, `{"cash_usd":90,"starting_usd":3,"version":2}`} {
		p := filepath.Join(t.TempDir(), "s.json")
		_ = os.WriteFile(p, []byte(body), 0o644)
		e3 := &Engine{statePath: p, cashUSD: StartingBalance, startingUSD: StartingBalance, pairs: map[string]*PairSnapshot{}}
		e3.loadState()
		if !approx(e3.startingUSD, 100) {
			t.Fatalf("missing/invalid starting_usd should default to 100, got %v (%s)", e3.startingUSD, body)
		}
	}
	// brand-new engine defaults
	if !approx(newTestEngine(t).Status().StartingUSD, 100) {
		t.Fatal("default starting must be 100")
	}
}

func TestProfileSizingScalesWithCustomBalance(t *testing.T) {
	cases := []struct {
		balance float64
		want    map[string]float64
	}{
		{50, map[string]float64{ProfileConservative: 7.5, ProfileMedium: 10, ProfileAggressive: 15}},
		{100, map[string]float64{ProfileConservative: 15, ProfileMedium: 20, ProfileAggressive: 30}},
		{1000, map[string]float64{ProfileConservative: 150, ProfileMedium: 200, ProfileAggressive: 300}},
		{10, map[string]float64{ProfileConservative: 5, ProfileMedium: 5, ProfileAggressive: 5}},
	}
	for _, c := range cases {
		for pid, want := range c.want {
			got := positionSizeUSD(c.balance, c.balance, profileFor(pid))
			if math.Abs(got-want) > 1e-9 {
				t.Errorf("balance %v %s: size %v want %v", c.balance, pid, got, want)
			}
		}
	}
	// capped at available cash (minus fee)
	if got := positionSizeUSD(1000, 4, profileFor(ProfileAggressive)); got != 4-SolanaFeeUSD {
		t.Errorf("cap at cash: %v", got)
	}
	if got := positionSizeUSD(10, 3, profileFor(ProfileMedium)); got != 3-SolanaFeeUSD {
		t.Errorf("min $5 capped at cash: %v", got)
	}
}

func TestBalanceHTTPEndpoints(t *testing.T) {
	e := newTestEngine(t)
	_, srv, err := startHTTPServer(e, 0)
	if err != nil {
		t.Skip("cannot bind: " + err.Error())
	}
	defer srv.Close()
	// startHTTPServer picks its own port; use the handler directly instead.
	h := srv.Handler
	post := func(path, body string) (int, StatusResponse, map[string]string) {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var st StatusResponse
		var er map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &st)
		_ = json.Unmarshal(rec.Body.Bytes(), &er)
		return rec.Code, st, er
	}
	if code, st, _ := post("/api/balance", `{"starting_usd": 250}`); code != 200 || !approx(st.StartingUSD, 250) || !approx(st.CashUSD, 250) {
		t.Fatalf("/api/balance 250: %d %+v", code, st)
	}
	for _, bad := range []string{`{"starting_usd": 9.99}`, `{"starting_usd": 1000000.5}`, `{"starting_usd": -1}`, `{}`, `nope`, `{"starting_usd": "abc"}`} {
		if code, _, er := post("/api/balance", bad); code != 400 {
			t.Errorf("/api/balance %s: code %d %v", bad, code, er)
		}
	}
	if st := e.Status(); !approx(st.StartingUSD, 250) {
		t.Fatalf("bad requests changed balance: %v", st.StartingUSD)
	}
	// plain reset keeps 250
	e.mu.Lock()
	e.cashUSD = 200
	e.mu.Unlock()
	if code, st, _ := post("/api/reset", ``); code != 200 || !approx(st.CashUSD, 250) || !approx(st.StartingUSD, 250) {
		t.Fatalf("/api/reset plain: %d %+v", code, st)
	}
	// reset with starting_usd sets it
	if code, st, _ := post("/api/reset", `{"starting_usd": 1000}`); code != 200 || !approx(st.CashUSD, 1000) || !approx(st.StartingUSD, 1000) {
		t.Fatalf("/api/reset with starting: %d %+v", code, st)
	}
	if code, _, _ := post("/api/reset", `{"starting_usd": 5}`); code != 400 {
		t.Fatalf("/api/reset invalid should be 400, got %d", code)
	}
	if st := e.Status(); !approx(st.StartingUSD, 1000) {
		t.Fatalf("invalid reset changed balance: %v", st.StartingUSD)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/balance", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 405 {
		t.Errorf("GET /api/balance: %d", rec.Code)
	}
	data, _ := os.ReadFile(e.statePath)
	var ps PersistedState
	_ = json.Unmarshal(data, &ps)
	if !approx(ps.StartingUSD, 1000) {
		t.Errorf("persisted after HTTP: %v", ps.StartingUSD)
	}
}
