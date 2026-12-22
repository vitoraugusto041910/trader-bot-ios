package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleCalendarJSON() string {
	return `[
	  {"title":"Core PCE Price Index m/m","country":"USD","date":"2026-12-23T08:30:00-05:00","impact":"High","forecast":"0.2%","previous":"0.3%"},
	  {"title":"Final GDP q/q","country":"USD","date":"2026-12-23T08:30:00-05:00","impact":"High","forecast":"4.3%","previous":"4.3%"},
	  {"title":"Unemployment Claims","country":"USD","date":"2026-12-24T08:30:00-05:00","impact":"Medium","forecast":"220K","previous":"215K"},
	  {"title":"CPI m/m","country":"EUR","date":"2026-12-23T04:00:00-05:00","impact":"High","forecast":"0.2%","previous":"0.1%"},
	  {"title":"Non-Farm Employment Change","country":"USD","date":"2026-12-26T08:30:00-05:00","impact":"High","forecast":"180K","previous":"150K"}
	]`
}

func TestNewsCalendarParsesHighImpactUSD(t *testing.T) {
	var raw []NewsEvent
	if err := json.Unmarshal([]byte(sampleCalendarJSON()), &raw); err != nil {
		t.Fatal(err)
	}
	got := filterHighImpactUSD(raw)
	if len(got) != 3 {
		t.Fatalf("esperava 3 eventos USD High, veio %d: %+v", len(got), got)
	}
	want := time.Date(2026, 12, 23, 13, 30, 0, 0, time.UTC).Unix()
	if got[0].Unix != want {
		t.Fatalf("timestamp UTC: got %d want %d", got[0].Unix, want)
	}
	if got[0].Title != "Core PCE Price Index m/m" || got[2].Title != "Non-Farm Employment Change" {
		t.Fatalf("títulos: %+v", got)
	}
}

func TestNewsCalendarFetchFiltersAndCaches(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleCalendarJSON()))
	}))
	t.Cleanup(srv.Close)
	c := &newsCache{url: srv.URL, client: srv.Client()}
	first := c.refresh(false)
	second := c.refresh(false)
	if hits != 1 {
		t.Fatalf("cache deveria evitar segundo fetch, hits=%d", hits)
	}
	if len(first) != 3 || len(second) != 3 {
		t.Fatalf("filtro: %d / %d", len(first), len(second))
	}
}

func newNewsTestEngine(t *testing.T) *Engine {
	t.Helper()
	fs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(fs.Close)
	m := NewMarketClient()
	m.jupBase = fs.URL
	m.dexBase = fs.URL
	m.okxBase = fs.URL
	m.krakenBase = fs.URL
	m.swissquoteBase = fs.URL
	e := &Engine{
		market:        m,
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		universe:      "forex",
		profile:       ProfileMedium,
		cashUSD:       1000,
		startingUSD:   1000,
		running:       true,
		newsMode:      NewsModeShield,
		pairs:         map[string]*PairSnapshot{"XAUUSD": {Symbol: "XAUUSD", Price: 2650}},
		cooldownUntil: map[string]int64{},
		wakeCh:        make(chan struct{}, 4),
		news:          &newsCache{url: fs.URL, client: fs.Client(), fetchedAt: time.Now()},
	}
	return e
}

func newsEventAt(title string, at time.Time) NewsEvent {
	return NewsEvent{Title: title, Country: "USD", Impact: "High", Date: at.UTC().Format(time.RFC3339), Unix: at.Unix()}
}

func TestShieldBlocksXAUInsideWindowAndAllowsOutside(t *testing.T) {
	e := newNewsTestEngine(t)
	eventAt := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	e.newsEvents = []NewsEvent{newsEventAt("Core PCE", eventAt)}
	tok, _ := findToken("XAUUSD")

	profitNow = func() time.Time { return eventAt.Add(-10 * time.Minute) }
	t.Cleanup(func() { profitNow = time.Now })
	_, err := e.executeOpen(tok, SideLong, 20, "Gráfico", "teste", 0.3, 0.6, 0.2, 0.1, 60, 2650)
	if err == nil || !strings.Contains(err.Error(), "Escudo") {
		t.Fatalf("escudo deveria bloquear 10 min antes, err=%v", err)
	}

	profitNow = func() time.Time { return eventAt.Add(10 * time.Minute) }
	_, err = e.executeOpen(tok, SideShort, 20, "Gráfico", "teste", 0.3, 0.6, 0.2, 0.1, 60, 2650)
	if err == nil || !strings.Contains(err.Error(), "Escudo") {
		t.Fatalf("escudo deveria bloquear 10 min depois, err=%v", err)
	}

	profitNow = func() time.Time { return eventAt.Add(-16 * time.Minute) }
	pos, err := e.executeOpen(tok, SideLong, 20, "Gráfico", "teste", 0.3, 0.6, 0.2, 0.1, 60, 2650)
	if err != nil || pos == nil {
		t.Fatalf("fora da janela o escudo deveria liberar, err=%v", err)
	}
}

func TestOffModeLeavesXAUEntriesUnchanged(t *testing.T) {
	e := newNewsTestEngine(t)
	e.newsMode = NewsModeOff
	eventAt := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	e.newsEvents = []NewsEvent{newsEventAt("CPI", eventAt)}
	profitNow = func() time.Time { return eventAt }
	t.Cleanup(func() { profitNow = time.Now })
	tok, _ := findToken("XAUUSD")
	pos, err := e.executeOpen(tok, SideLong, 20, "Gráfico", "teste", 0.3, 0.6, 0.2, 0.1, 60, 2650)
	if err != nil || pos == nil {
		t.Fatalf("desligado não deveria bloquear, err=%v", err)
	}
}

func TestHunterHoldsPreNewsAndFiresBreakout(t *testing.T) {
	e := newNewsTestEngine(t)
	e.newsMode = NewsModeHunter
	eventAt := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	e.newsEvents = []NewsEvent{newsEventAt("Non-Farm Employment Change", eventAt)}
	tok, _ := findToken("XAUUSD")

	profitNow = func() time.Time { return eventAt.Add(-90 * time.Second) }
	t.Cleanup(func() { profitNow = time.Now })
	e.maybeFireNewsHunter(2650)
	if e.newsRefPrice != 2650 {
		t.Fatalf("deveria gravar preço de referência, got %v", e.newsRefPrice)
	}
	_, err := e.executeOpen(tok, SideLong, 20, "Gráfico", "especulativo", 0.3, 0.6, 0.2, 0.1, 60, 2650)
	if err == nil || !strings.Contains(err.Error(), "Caçador") {
		t.Fatalf("caçador deveria segurar entrada pré-notícia, err=%v", err)
	}

	profitNow = func() time.Time { return eventAt.Add(2 * time.Minute) }
	e.maybeFireNewsHunter(2651) // +0.04%, abaixo do limiar
	if len(e.positions) != 0 {
		t.Fatal("movimento pequeno não deveria disparar")
	}
	e.maybeFireNewsHunter(2656.0) // +0.226%
	if len(e.positions) != 1 || e.positions[0].Side != SideLong {
		t.Fatalf("estouro de alta deveria abrir LONG, pos=%+v", e.positions)
	}
	if e.positions[0].Strategy != "CAÇADOR DE NOTÍCIA" {
		t.Fatalf("tag: %s", e.positions[0].Strategy)
	}
}

func TestHunterFiresShortOnDownBreakout(t *testing.T) {
	e := newNewsTestEngine(t)
	e.newsMode = NewsModeHunter
	eventAt := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	e.newsEvents = []NewsEvent{newsEventAt("FOMC Statement", eventAt)}
	profitNow = func() time.Time { return eventAt.Add(-60 * time.Second) }
	t.Cleanup(func() { profitNow = time.Now })
	e.maybeFireNewsHunter(2650)

	profitNow = func() time.Time { return eventAt.Add(3 * time.Minute) }
	e.maybeFireNewsHunter(2649)
	e.maybeFireNewsHunter(2644) // -0.226%
	if len(e.positions) != 1 || e.positions[0].Side != SideShort {
		t.Fatalf("estouro de baixa deveria abrir SHORT, pos=%+v", e.positions)
	}
}

func TestHunterRespectsDailyProfitLock(t *testing.T) {
	e := newNewsTestEngine(t)
	e.newsMode = NewsModeHunter
	e.dailyProfitTarget = 10
	e.profitLockDay = localDayKey(time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC))
	eventAt := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	e.newsEvents = []NewsEvent{newsEventAt("CPI", eventAt)}
	profitNow = func() time.Time { return eventAt.Add(-60 * time.Second) }
	t.Cleanup(func() { profitNow = time.Now })
	e.maybeFireNewsHunter(2650)
	profitNow = func() time.Time { return eventAt.Add(2 * time.Minute) }
	e.maybeFireNewsHunter(2651)
	e.maybeFireNewsHunter(2656)
	if len(e.positions) != 0 {
		t.Fatal("meta diária deveria impedir o disparo do caçador")
	}
}
