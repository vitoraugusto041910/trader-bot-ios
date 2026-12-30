package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	journalMaxAge  = 180 * 24 * time.Hour
	journalMaxKeep = 5000
)

type JournalSnap struct {
	Score      int     `json:"score"`
	Verdict    string  `json:"verdict"`
	Reason     string  `json:"reason"`
	RSI15m     float64 `json:"rsi_15m"`
	EMADistATR float64 `json:"ema_dist_atr"`
	ATRPct     float64 `json:"atr_pct"`
	SpreadPct  float64 `json:"spread_pct"`
	Trend1h    string  `json:"trend_1h"`
	VolRatio   float64 `json:"vol_ratio"`
	Setup      string  `json:"setup"`
}

type JournalEntry struct {
	ID          string      `json:"id"`
	Book        string      `json:"book"`
	Symbol      string      `json:"symbol"`
	Side        string      `json:"side"`
	AssetClass  string      `json:"asset_class"`
	Leverage    float64     `json:"leverage"`
	Strategy    string      `json:"strategy"`
	Profile     string      `json:"profile,omitempty"`
	CostUSD     float64     `json:"cost_usd,omitempty"`
	ProceedsUSD float64     `json:"proceeds_usd,omitempty"`
	EntryPrice  float64     `json:"entry_price"`
	ExitPrice   float64     `json:"exit_price"`
	OpenedAt    int64       `json:"opened_at"`
	ClosedAt    int64       `json:"closed_at"`
	PnLUSD      float64     `json:"pnl_usd"`
	PnLPct      float64     `json:"pnl_pct"`
	FeeUSD      float64     `json:"fee_usd"`
	ExitReason  string      `json:"exit_reason"`
	Route       string      `json:"route"`
	Venue       string      `json:"venue,omitempty"`
	Stage       string      `json:"stage,omitempty"`
	RiskLevel    string      `json:"risk_level,omitempty"`
	NewsImpact   int         `json:"news_impact,omitempty"`
	NewsHeadline string      `json:"news_headline,omitempty"`
	MFEPct      float64     `json:"mfe_pct"`
	MAEPct      float64     `json:"mae_pct"`
	DurationS   int64       `json:"duration_s"`
	TPPct       float64     `json:"tp_pct"`
	Entry       JournalSnap `json:"entry"`
}

type journalFile struct {
	Sim  []JournalEntry `json:"sim"`
	Real []JournalEntry `json:"real"`
}

var journalMu sync.Mutex

func journalPath(statePath string) string {
	if statePath == "" {
		statePath = resolveStatePath()
	}
	return filepath.Join(filepath.Dir(statePath), "trader_bot_journal.json")
}

func loadJournal(statePath string) journalFile {
	raw, err := os.ReadFile(journalPath(statePath))
	if err != nil {
		return journalFile{}
	}
	var file journalFile
	_ = json.Unmarshal(raw, &file)
	if file.Sim == nil {
		file.Sim = []JournalEntry{}
	}
	if file.Real == nil {
		file.Real = []JournalEntry{}
	}
	return file
}

func saveJournal(statePath string, file journalFile) {
	file.Sim = pruneJournal(file.Sim)
	file.Real = pruneJournal(file.Real)
	data, err := json.Marshal(file)
	if err != nil {
		return
	}
	path := journalPath(statePath)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, path)
	}
}

func pruneJournal(rows []JournalEntry) []JournalEntry {
	cut := time.Now().Add(-journalMaxAge).Unix()
	kept := rows[:0]
	for _, row := range rows {
		if row.ClosedAt == 0 || row.ClosedAt >= cut {
			kept = append(kept, row)
		}
	}
	if len(kept) > journalMaxKeep {
		kept = kept[len(kept)-journalMaxKeep:]
	}
	return kept
}

func journalHas(rows []JournalEntry, id string) bool {
	for _, row := range rows {
		if row.ID == id {
			return true
		}
	}
	return false
}

func (e *Engine) journalBook() string {
	if e.realModeLocked() {
		return "real"
	}
	return "paper"
}

func snapshotFromPair(ps *PairSnapshot, price float64) JournalSnap {
	if ps == nil || ps.Analysis == nil {
		return JournalSnap{}
	}
	an := ps.Analysis
	setup := ""
	pat := strings.ToLower(an.Pattern)
	if strings.Contains(pat, "pullback") {
		setup = "pullback"
	} else if strings.Contains(pat, "romp") || strings.Contains(strings.ToLower(an.Reason), "rompimento") {
		setup = "breakout"
	}
	return JournalSnap{
		Score: an.Score, Verdict: an.Verdict, Reason: an.Reason, RSI15m: an.RSI15m,
		ATRPct: an.ATR15mPct, SpreadPct: an.SpreadPct, Trend1h: an.Trend1h, VolRatio: an.VolRatio, Setup: setup,
	}
}

func excursionPct(side string, entry, peak, trough float64) (float64, float64) {
	if entry <= 0 {
		return 0, 0
	}
	if side == SideShort {
		mfe := 0.0
		mae := 0.0
		if peak > 0 {
			mfe = (entry - peak) / entry * 100
		}
		if trough > 0 {
			mae = (trough - entry) / entry * 100
		}
		return mfe, mae
	}
	mfe := 0.0
	mae := 0.0
	if peak > 0 {
		mfe = (peak - entry) / entry * 100
	}
	if trough > 0 {
		mae = (entry - trough) / entry * 100
	}
	return mfe, mae
}

func (e *Engine) appendJournalLocked(tr TradeRecord, pos Position) {
	book := e.journalBook()
	journalMu.Lock()
	defer journalMu.Unlock()
	file := loadJournal(e.statePath)
	rows := file.Sim
	if book == "real" {
		rows = file.Real
	}
	if journalHas(rows, tr.ID) {
		return
	}
	mfe, mae := excursionPct(pos.NormalizedSide(), pos.EntryPrice, pos.PeakPrice, pos.TroughPrice)
	tpPct := 0.0
	if pos.EntryPrice > 0 && pos.TakeProfit > 0 {
		if pos.NormalizedSide() == SideShort {
			tpPct = (pos.EntryPrice - pos.TakeProfit) / pos.EntryPrice * 100
		} else {
			tpPct = (pos.TakeProfit - pos.EntryPrice) / pos.EntryPrice * 100
		}
	}
	entry := JournalEntry{
		ID: tr.ID, Book: book, Symbol: tr.Symbol, Side: pos.NormalizedSide(), AssetClass: tr.AssetClass,
		Leverage: tr.Leverage, Strategy: tr.Strategy, Profile: e.profile, CostUSD: tr.CostUSD, ProceedsUSD: tr.ProceedsUSD,
		EntryPrice: tr.EntryPrice, ExitPrice: tr.ExitPrice,
		OpenedAt: tr.OpenedAt, ClosedAt: tr.ClosedAt, PnLUSD: tr.PnLUSD, PnLPct: tr.PnLPct, FeeUSD: tr.FeeUSD,
		ExitReason: tr.ExitReason, Route: tr.Route, Venue: venueOf(pos, tr.Route), RiskLevel: pos.RiskLevel, NewsImpact: pos.NewsImpact, NewsHeadline: pos.NewsHeadline, MFEPct: mfe, MAEPct: mae,
		DurationS: tr.ClosedAt - tr.OpenedAt, TPPct: tpPct, Entry: pos.EntrySnap,
	}
	rows = append(rows, entry)
	if book == "real" {
		file.Real = rows
	} else {
		file.Sim = rows
	}
	saveJournal(e.statePath, file)
}

func (e *Engine) seedJournalLocked() {
	book := e.journalBook()
	journalMu.Lock()
	defer journalMu.Unlock()
	file := loadJournal(e.statePath)
	rows := file.Sim
	if book == "real" {
		rows = file.Real
	}
	changed := false
	for _, tr := range e.trades {
		id := tr.ID
		if id == "" {
			id = tr.Symbol + "-" + strconv.FormatInt(tr.ClosedAt, 10)
		}
		if journalHas(rows, id) {
			continue
		}
		rows = append(rows, JournalEntry{
			ID: id, Book: book, Symbol: tr.Symbol, Side: tr.Side, AssetClass: tr.AssetClass, Leverage: tr.Leverage,
			Strategy: tr.Strategy, CostUSD: tr.CostUSD, ProceedsUSD: tr.ProceedsUSD, EntryPrice: tr.EntryPrice, ExitPrice: tr.ExitPrice, OpenedAt: tr.OpenedAt, ClosedAt: tr.ClosedAt,
			PnLUSD: tr.PnLUSD, PnLPct: tr.PnLPct, FeeUSD: tr.FeeUSD, ExitReason: tr.ExitReason, Route: tr.Route,
			DurationS: tr.ClosedAt - tr.OpenedAt,
		})
		changed = true
	}
	if !changed {
		return
	}
	if book == "real" {
		file.Real = rows
	} else {
		file.Sim = rows
	}
	saveJournal(e.statePath, file)
}

func registerJournalRoutes(mux *http.ServeMux, desk *Desk) {
	mux.HandleFunc("/api/journal", func(w http.ResponseWriter, r *http.Request) {
		desk.paper.mu.Lock()
		desk.paper.seedJournalLocked()
		desk.paper.mu.Unlock()
		desk.real.mu.Lock()
		desk.real.seedJournalLocked()
		desk.real.mu.Unlock()
		journalMu.Lock()
		file := loadJournal(desk.statePath)
		journalMu.Unlock()
		if file.Sim == nil {
			file.Sim = []JournalEntry{}
		}
		if file.Real == nil {
			file.Real = []JournalEntry{}
		}
		writeJSON(w, http.StatusOK, file)
	})
}
