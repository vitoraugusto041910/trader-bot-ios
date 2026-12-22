package main

import (
	"strings"
	"testing"
	"time"
)

func smartPos(unreal float64) Position {
	return Position{
		ID: "p1", Symbol: "WIF", Mint: AllTokens[0].Mint, Decimals: 6,
		Side: SideLong, AssetClass: AssetClassSolana, Qty: 40, EntryPrice: 1, CurrentPrice: 2,
		CostUSD: 40, UnrealizedUSD: unreal, StopLoss: 0.5,
	}
}

func favorableWIF(e *Engine) {
	e.pairs["WIF"].Analysis = &ChartAnalysis{Trend1h: TrendUp, Structure15m: TrendUp, Verdict: "MANTER"}
}

func againstWIF(e *Engine) {
	e.pairs["WIF"].Analysis = &ChartAnalysis{Trend1h: TrendDown, Structure15m: TrendDown, Verdict: "VENDER", ShouldSell: true}
}

func TestSmartTrailingOffKeepsFixedTarget(t *testing.T) {
	e := newProfitTestEngine(t)
	e.profitSmart = false
	e.dailyProfitTarget = 50
	e.positions = []Position{smartPos(55)}
	favorableWIF(e)
	e.enforceProfitTarget()
	if len(e.positions) != 0 || e.trades[0].ExitReason != profitExitReason {
		t.Fatalf("toggle OFF deve fechar na meta fixa: pos=%d trades=%+v", len(e.positions), e.trades)
	}
}

func TestSmartNearTargetClosesOnTrendReversal(t *testing.T) {
	e := newProfitTestEngine(t)
	e.profitSmart = true
	e.dailyProfitTarget = 50
	e.positions = []Position{smartPos(48)}
	againstWIF(e)
	e.enforceProfitTarget()
	if len(e.positions) != 0 {
		t.Fatal("proteção deveria fechar quando a tendência vira contra")
	}
	if e.trades[0].ExitReason != "META INTELIGENTE (PROTEÇÃO)" || !e.Status().ProfitLocked {
		t.Fatalf("motivo/lock: %+v locked=%v", e.trades[0], e.Status().ProfitLocked)
	}
}

func TestSmartNearTargetClosesOnPeakPullback(t *testing.T) {
	e := newProfitTestEngine(t)
	e.profitSmart = true
	e.dailyProfitTarget = 50
	e.profitPeakUSD = 48
	e.profitPeakDay = localDayKey(time.Now())
	e.positions = []Position{smartPos(45.5)}
	favorableWIF(e)
	e.enforceProfitTarget()
	if len(e.positions) != 0 || e.trades[0].ExitReason != "META INTELIGENTE (PROTEÇÃO)" {
		t.Fatalf("pullback da máxima deveria proteger: %+v", e.trades)
	}
}

func TestSmartBeyondTargetRidesAndBlocksEntries(t *testing.T) {
	e := newProfitTestEngine(t)
	e.profitSmart = true
	e.dailyProfitTarget = 50
	e.positions = []Position{smartPos(56)}
	favorableWIF(e)
	e.enforceProfitTarget()
	if len(e.positions) != 1 || e.Status().ProfitLocked {
		t.Fatal("tendência a favor acima da meta deve continuar aberta")
	}
	if !e.Status().ProfitTrailing || e.Status().ProfitFloorUSD < 50 {
		t.Fatalf("trailing/piso: %+v", e.Status())
	}
	tok, _ := findToken("WIF")
	_, err := e.executeOpen(tok, SideLong, 20, "Gráfico", "teste", 2, 4, 1, 1, 60, 2)
	if err == nil || !strings.Contains(err.Error(), "meta diária") {
		t.Fatalf("acima da meta não pode abrir trade novo: %v", err)
	}
}

func TestSmartFloorClosesWithoutDroppingBelowTarget(t *testing.T) {
	e := newProfitTestEngine(t)
	e.profitSmart = true
	e.dailyProfitTarget = 50
	e.profitPeakUSD = 60
	e.profitPeakDay = localDayKey(time.Now())
	e.profitTrailDay = localDayKey(time.Now())
	pos := smartPos(56.5)
	pos.CurrentPrice = 2.5
	e.positions = []Position{pos}
	favorableWIF(e)
	e.enforceProfitTarget()
	if len(e.positions) != 0 {
		t.Fatal("piso dinâmico deveria fechar no recuo")
	}
	if e.trades[0].ExitReason != "META INTELIGENTE (TRAILING)" {
		t.Fatalf("motivo: %s", e.trades[0].ExitReason)
	}
	if e.Status().DailyPnLUSD+1e-6 < 50 {
		t.Fatalf("lucro travado caiu abaixo da meta: %.2f", e.Status().DailyPnLUSD)
	}
}

func TestSmartLocksImmediatelyWhenTargetHitFlat(t *testing.T) {
	e := newProfitTestEngine(t)
	e.profitSmart = true
	e.dailyProfitTarget = 50
	e.trades = []TradeRecord{{ID: "t1", Symbol: "WIF", PnLUSD: 50, ClosedAt: time.Now().Unix()}}
	e.enforceProfitTarget()
	if e.running || !e.Status().ProfitLocked {
		t.Fatal("meta realizada sem posição aberta deve pausar na hora")
	}
}

func TestSmartResumeAndNextDayReset(t *testing.T) {
	e := newProfitTestEngine(t)
	e.profitSmart = true
	e.dailyProfitTarget = 50
	e.profitLockDay = localDayKey(time.Now())
	e.profitTrailDay = localDayKey(time.Now())
	e.profitPeakUSD = 60
	e.profitPeakDay = localDayKey(time.Now())
	e.running = false
	e.ResumeProfitTargetToday()
	if e.Status().ProfitLocked || e.profitTrailDay != "" || e.profitPeakUSD != 0 {
		t.Fatal("Retomar hoje deve limpar trava e trailing")
	}

	e.profitLockDay = localDayKey(time.Now())
	e.profitResumeDay = ""
	e.profitPeakDay = localDayKey(time.Now())
	e.profitPeakUSD = 60
	profitNow = func() time.Time { return time.Now().Add(26 * time.Hour) }
	t.Cleanup(func() { profitNow = time.Now })
	e.enforceProfitTarget()
	if e.Status().ProfitLocked || e.profitPeakUSD != 0 {
		t.Fatal("dia seguinte deve zerar trava e máxima")
	}
}
