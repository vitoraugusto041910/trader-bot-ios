package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newProfitTestEngine(t *testing.T) *Engine {
	t.Helper()
	fs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(fs.Close)
	m := NewMarketClient()
	m.jupBase = fs.URL
	m.dexBase = fs.URL
	return &Engine{
		market:        m,
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		universe:      "memecoins",
		profile:       ProfileMedium,
		cashUSD:       1000,
		startingUSD:   1000,
		running:       true,
		pairs:         map[string]*PairSnapshot{"WIF": {Symbol: "WIF", Mint: AllTokens[0].Mint, Price: 2}},
		cooldownUntil: map[string]int64{},
		wakeCh:        make(chan struct{}, 4),
	}
}

func TestProfitTargetTriggersOnRealizedPnL(t *testing.T) {
	e := newProfitTestEngine(t)
	e.dailyProfitTarget = 50
	e.trades = []TradeRecord{{ID: "t1", Symbol: "WIF", PnLUSD: 50, ClosedAt: time.Now().Unix()}}
	e.enforceProfitTarget()
	if e.running {
		t.Fatal("bot deveria pausar ao bater a meta realizada")
	}
	if !e.Status().ProfitLocked {
		t.Fatal("status deveria marcar profit_locked")
	}
	if !strings.Contains(e.banner.Text, "Meta diária batida") {
		t.Fatalf("banner: %s", e.banner.Text)
	}
}

func TestProfitTargetClosesOpenPositionsOnUnrealized(t *testing.T) {
	e := newProfitTestEngine(t)
	e.dailyProfitTarget = 50
	e.trades = []TradeRecord{{ID: "t1", Symbol: "WIF", PnLUSD: 10, ClosedAt: time.Now().Unix()}}
	e.positions = []Position{{
		ID: "p1", Symbol: "WIF", Mint: AllTokens[0].Mint, Decimals: 6,
		Side: SideLong, AssetClass: AssetClassSolana, Qty: 40, EntryPrice: 1, CurrentPrice: 2.2,
		CostUSD: 40, UnrealizedUSD: 45, StopLoss: 0.5,
	}}
	e.enforceProfitTarget()
	if len(e.positions) != 0 {
		t.Fatalf("posição aberta deveria fechar, restou %d", len(e.positions))
	}
	if len(e.trades) == 0 || e.trades[0].ExitReason != profitExitReason {
		t.Fatalf("fechamento sem motivo META DIÁRIA: %+v", e.trades)
	}
	if e.running || !e.Status().ProfitLocked {
		t.Fatal("bot deveria ficar pausado depois de travar o lucro")
	}
}

func TestProfitTargetBlocksNewEntries(t *testing.T) {
	e := newProfitTestEngine(t)
	e.dailyProfitTarget = 50
	e.profitLockDay = localDayKey(time.Now())
	tok, _ := findToken("WIF")
	_, err := e.executeOpen(tok, SideLong, 20, "Gráfico", "teste", 2, 4, 1, 1, 60, 2)
	if err == nil || !strings.Contains(err.Error(), "meta diária") {
		t.Fatalf("entrada deveria ser bloqueada, err=%v", err)
	}
}

func TestProfitTargetManualResume(t *testing.T) {
	e := newProfitTestEngine(t)
	e.dailyProfitTarget = 50
	e.profitLockDay = localDayKey(time.Now())
	e.profitHitPnL = 52
	e.running = false
	e.ResumeProfitTargetToday()
	if !e.running || e.Status().ProfitLocked {
		t.Fatal("Retomar hoje deveria liberar o bot no mesmo dia")
	}
	tok, _ := findToken("WIF")
	_, err := e.executeOpen(tok, SideLong, 20, "Manual", "teste", 2, 4, 1, 1, 60, 2)
	if err != nil && strings.Contains(err.Error(), "meta diária") {
		t.Fatalf("após retomar a entrada não pode continuar bloqueada: %v", err)
	}
}

func TestProfitResumeSurvivesLaterTicks(t *testing.T) {
	for _, smart := range []bool{false, true} {
		e := newProfitTestEngine(t)
		e.profitSmart = smart
		e.dailyProfitTarget = 50
		e.trades = []TradeRecord{{ID: "t1", Symbol: "WIF", PnLUSD: 55, ClosedAt: time.Now().Unix()}}
		e.enforceProfitTarget()
		if e.running || !e.Status().ProfitLocked {
			t.Fatalf("smart=%v: deveria pausar ao bater a meta", smart)
		}
		e.Start()
		if !e.running || e.Status().ProfitLocked || !e.Status().ProfitResumedToday {
			t.Fatalf("smart=%v: Iniciar/Retomar deveria despausar", smart)
		}
		e.enforceProfitTarget()
		e.enforceProfitTarget()
		if !e.running || e.Status().ProfitLocked {
			t.Fatalf("smart=%v: o tick seguinte não pode pausar de novo com o PnL já realizado", smart)
		}
		if e.Status().DailyPnLUSD+1e-9 < 50 {
			t.Fatalf("smart=%v: PnL do dia deveria continuar acima da meta", smart)
		}
	}
}

func TestProfitTargetResetsNextDay(t *testing.T) {
	e := newProfitTestEngine(t)
	e.dailyProfitTarget = 50
	e.profitLockDay = localDayKey(time.Now())
	e.running = false
	profitNow = func() time.Time { return time.Now().Add(26 * time.Hour) }
	t.Cleanup(func() { profitNow = time.Now })
	e.enforceProfitTarget()
	if e.Status().ProfitLocked {
		t.Fatal("no dia seguinte o limitador deve destravar sozinho")
	}
	tok, _ := findToken("WIF")
	_, err := e.executeOpen(tok, SideLong, 20, "Manual", "teste", 2, 4, 1, 1, 60, 2)
	if err != nil && strings.Contains(err.Error(), "meta diária") {
		t.Fatalf("dia seguinte ainda bloqueado: %v", err)
	}
}
