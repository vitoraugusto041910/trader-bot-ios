package main

import (
	"path/filepath"
	"testing"
)

func TestSeedJournalFromExistingTrades(t *testing.T) {
	dir := t.TempDir()
	e := &Engine{
		tradeMode: TradeModePaper,
		statePath: filepath.Join(dir, "state.json"),
		trades: []TradeRecord{{
			ID: "tr-1", Symbol: "WIF", Side: "SELL", EntryPrice: 1, ExitPrice: 1.1,
			PnLUSD: 2, ClosedAt: 1_800_000_000, OpenedAt: 1_799_999_000, ExitReason: "ALVO",
		}},
	}
	e.seedJournalLocked()
	file := loadJournal(e.statePath)
	if len(file.Sim) != 1 || file.Sim[0].ID != "tr-1" {
		t.Fatalf("seed não gravou o trade antigo: %+v", file.Sim)
	}
	if file.Real == nil {
		t.Fatal("real deve serializar como lista vazia")
	}
}
