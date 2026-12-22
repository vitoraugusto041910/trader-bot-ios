package main

import (
	"fmt"
	"net/http"
)

// MT5SignalPayload is served at GET /api/mt5/signal for TraderBotXAUUSD.mq5.
type MT5SignalPayload struct {
	Symbol      string  `json:"symbol"`
	Action      string  `json:"action"`    // "BUY", "SELL", "CLOSE", "HOLD"
	Direction   string  `json:"direction"` // "LONG", "SHORT", ""
	Score       int     `json:"score"`
	Entry       float64 `json:"entry"`
	StopLoss    float64 `json:"stop_loss"`
	TakeProfit  float64 `json:"take_profit"`
	SLPct       float64 `json:"sl_pct"`
	TPPct       float64 `json:"tp_pct"`
	RiskPct     float64 `json:"risk_pct"`
	Leverage    float64 `json:"leverage"`
	SpreadPct   float64 `json:"spread_pct"`
	Profile     string  `json:"profile"`
	Verdict     string  `json:"verdict"`
	Reason      string  `json:"reason"`
	ForexClosed bool    `json:"forex_closed"`
	PaperMode   bool    `json:"paper_mode"`
	Timestamp   int64   `json:"timestamp"`
	SignalID    string  `json:"signal_id"`
}

// MT5StatusPayload is served at GET /api/mt5/status.
type MT5StatusPayload struct {
	BridgeReady     bool   `json:"bridge_ready"`
	SignalURL       string `json:"signal_url"`
	Symbol          string `json:"symbol"`
	Profile         string `json:"profile"`
	Running         bool   `json:"running"`
	ForexClosed     bool   `json:"forex_closed"`
	LastUpdate      int64  `json:"last_update"`
	HasOpenPosition bool   `json:"has_open_position"`
	OpenSide        string `json:"open_side,omitempty"`
	EAFile          string `json:"ea_file"`
	PaperMode       bool   `json:"paper_mode"`
}

// BuildMT5Signal produces a clean, deterministic MT5 signal snapshot from the latest XAUUSD analysis.
func (e *Engine) BuildMT5Signal() MT5SignalPayload {
	e.mu.RLock()
	profID := normalizeProfile(e.profile)
	prof := profileFor(profID)
	levSetting := normalizeForexLeverageSetting(e.forexLeverage)
	ps := e.pairs["XAUUSD"]
	var openPos *Position
	for i := range e.positions {
		if e.positions[i].Symbol == "XAUUSD" {
			cp := e.positions[i]
			openPos = &cp
			break
		}
	}
	e.mu.RUnlock()

	now := nowUnix()
	closed := isForexMarketClosed(now)
	payload := MT5SignalPayload{
		Symbol:      "XAUUSD",
		Action:      "HOLD",
		Direction:   "",
		RiskPct:     prof.ForexRiskPct,
		Leverage:    effectiveForexLeverage(levSetting, prof),
		Profile:     profID,
		Verdict:     VerdictWait,
		Reason:      "Aguardando análise de XAUUSD",
		ForexClosed: closed,
		PaperMode:   true,
		Timestamp:   now,
	}

	if ps != nil {
		payload.Entry = round2(ps.Price)
		payload.SpreadPct = round2(ps.SpreadPct)
		if ps.UpdatedAt > 0 {
			payload.Timestamp = ps.UpdatedAt
		}
		if ps.Analysis != nil {
			an := ps.Analysis
			payload.Score = an.Score
			payload.SLPct = an.SLPct
			payload.TPPct = an.TPPct
			payload.Verdict = an.Verdict
			payload.Reason = an.Reason
			payload.Direction = an.Direction
			if an.ForexClosed {
				payload.ForexClosed = true
			}

			if !payload.ForexClosed {
				if openPos != nil && an.ShouldSell {
					payload.Action = "CLOSE"
					payload.Direction = openPos.NormalizedSide()
					payload.Reason = an.SellReason
				} else if openPos == nil && an.ShouldBuy && payload.Entry > 0 {
					payload.Action = "BUY"
					payload.Direction = SideLong
					payload.SLPct = clampForexSLPct(an.SLPct, payload.Leverage)
					payload.StopLoss = round2(payload.Entry * (1.0 - payload.SLPct/100.0))
					tpPct := an.TPPct
					if tpPct <= 0 {
						tpPct = round2(an.SLPct * 2.0)
					}
					payload.TPPct = tpPct
					payload.TakeProfit = round2(payload.Entry * (1.0 + tpPct/100.0))
				} else if openPos == nil && an.ShouldShort && payload.Entry > 0 {
					payload.Action = "SELL"
					payload.Direction = SideShort
					payload.SLPct = clampForexSLPct(an.SLPct, payload.Leverage)
					payload.StopLoss = round2(payload.Entry * (1.0 + payload.SLPct/100.0))
					tpPct := an.TPPct
					if tpPct <= 0 {
						tpPct = round2(an.SLPct * 2.0)
					}
					payload.TPPct = tpPct
					payload.TakeProfit = round2(payload.Entry * (1.0 - tpPct/100.0))
				}
			}
		}
	}

	if payload.ForexClosed {
		payload.Action = "HOLD"
		payload.Reason = "Mercado Forex fechado (fim de semana)"
	}

	// Deterministic signal ID bucketed to 5m candle window for MT5 deduplication
	bucket := payload.Timestamp / 300
	payload.SignalID = fmt.Sprintf("xau-%s-%s-%d", profID, payload.Action, bucket)
	return payload
}

// BuildMT5Status returns bridge metadata for UI & diagnostics.
func (e *Engine) BuildMT5Status() MT5StatusPayload {
	e.mu.RLock()
	profID := normalizeProfile(e.profile)
	running := e.running
	bridgeURL := e.mt5BridgeURL()
	var lastUpd int64
	if ps, ok := e.pairs["XAUUSD"]; ok && ps != nil {
		lastUpd = ps.UpdatedAt
	}
	hasPos := false
	openSide := ""
	for _, p := range e.positions {
		if p.Symbol == "XAUUSD" {
			hasPos = true
			openSide = p.NormalizedSide()
			break
		}
	}
	e.mu.RUnlock()

	return MT5StatusPayload{
		BridgeReady:     true,
		SignalURL:       bridgeURL,
		Symbol:          "XAUUSD",
		Profile:         profID,
		Running:         running,
		ForexClosed:     isForexMarketClosed(nowUnix()),
		LastUpdate:      lastUpd,
		HasOpenPosition: hasPos,
		OpenSide:        openSide,
		EAFile:          "mt5/TraderBotXAUUSD.mq5",
		PaperMode:       true,
	}
}

func registerMT5Routes(mux *http.ServeMux, engine *Engine) {
	mux.HandleFunc("/api/mt5/signal", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, engine.BuildMT5Signal())
	})
	mux.HandleFunc("/api/mt5/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, engine.BuildMT5Status())
	})
}
