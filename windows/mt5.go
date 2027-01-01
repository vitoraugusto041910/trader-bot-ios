package main

import (
	"fmt"
	"net/http"
	"time"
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
// An open paper XAUUSD position is mirrored as BUY/SELL with a stable position-scoped SignalID so MT5
// still receives the entry after the local engine fills in the same tick. A close in the last 120s
// is forwarded as CLOSE when the position is already gone between MT5 polls.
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
	var latestClose *TradeRecord
	for i := range e.trades {
		tr := e.trades[i]
		if tr.Symbol != "XAUUSD" || tr.ClosedAt <= 0 {
			continue
		}
		if latestClose == nil || tr.ClosedAt > latestClose.ClosedAt {
			cp := tr
			latestClose = &cp
		}
	}
	e.mu.RUnlock()

	now := e.currentTime().Unix()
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

	var an *ChartAnalysis
	if ps != nil {
		payload.Entry = round2(ps.Price)
		payload.SpreadPct = round2(ps.SpreadPct)
		if ps.UpdatedAt > 0 {
			payload.Timestamp = ps.UpdatedAt
		}
		if ps.Analysis != nil {
			an = ps.Analysis
			payload.Score = an.Score
			payload.SLPct = an.SLPct
			payload.TPPct = an.TPPct
			payload.Verdict = an.Verdict
			payload.Reason = an.Reason
			payload.Direction = an.Direction
			if an.ForexClosed {
				payload.ForexClosed = true
			}
		}
	}

	histCloseAt := int64(0)
	if !payload.ForexClosed && openPos != nil {
		if ps != nil && an != nil && an.ShouldSell {
			payload.Action = "CLOSE"
			payload.Direction = openPos.NormalizedSide()
			payload.Reason = an.SellReason
		} else {
			fillMirroredXAUEntry(&payload, openPos, ps, prof, an)
		}
	} else if !payload.ForexClosed && openPos == nil && an != nil && payload.Entry > 0 && an.ShouldBuy {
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
	} else if !payload.ForexClosed && openPos == nil && an != nil && payload.Entry > 0 && an.ShouldShort {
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
	} else if !payload.ForexClosed && openPos == nil && latestClose != nil && now-latestClose.ClosedAt <= 120 {
		payload.Action = "CLOSE"
		histCloseAt = latestClose.ClosedAt
		if latestClose.ExitReason != "" {
			payload.Reason = latestClose.ExitReason
		} else {
			payload.Reason = "Posição XAUUSD encerrada no Trader Bot"
		}
		if latestClose.Side == SideShort {
			payload.Direction = SideShort
		} else if latestClose.Side != "" {
			payload.Direction = SideLong
		}
	}

	if payload.ForexClosed {
		payload.Action = "HOLD"
		payload.Reason = "Mercado Forex fechado (fim de semana)"
		histCloseAt = 0
	}

	if !payload.ForexClosed && openPos != nil && (payload.Action == "BUY" || payload.Action == "SELL" || payload.Action == "CLOSE") {
		payload.SignalID = fmt.Sprintf("xau-%s-%s-pos-%d", profID, payload.Action, openPos.OpenedAt)
	} else if !payload.ForexClosed && payload.Action == "CLOSE" && histCloseAt > 0 {
		payload.SignalID = fmt.Sprintf("xau-%s-CLOSE-hist-%d", profID, histCloseAt)
	} else {
		bucket := payload.Timestamp / 300
		payload.SignalID = fmt.Sprintf("xau-%s-%s-%d", profID, payload.Action, bucket)
	}
	return payload
}

func (e *Engine) currentTime() time.Time {
	if e.clock != nil {
		return e.clock()
	}
	return time.Now()
}

// fillMirroredXAUEntry copies an active paper XAUUSD position into an MT5 entry signal.
// Score is at least 65 so the EA default MinScore does not drop a position the bot already holds.
func fillMirroredXAUEntry(payload *MT5SignalPayload, openPos *Position, ps *PairSnapshot, prof RiskProfile, an *ChartAnalysis) {
	if openPos.NormalizedSide() == SideShort {
		payload.Action = "SELL"
		payload.Direction = SideShort
	} else {
		payload.Action = "BUY"
		payload.Direction = SideLong
	}

	entry := openPos.EntryPrice
	if entry <= 0 && ps != nil {
		entry = ps.Price
	}
	payload.Entry = round2(entry)

	lev := payload.Leverage
	if openPos.Leverage > 0 {
		lev = openPos.Leverage
	}
	payload.Leverage = lev

	slPct := 0.0
	tpPct := 0.0
	if an != nil {
		slPct = an.SLPct
		tpPct = an.TPPct
	}
	if slPct <= 0 {
		slPct = prof.ForexSLMinPct
	}
	slPct = clampForexSLPct(slPct, lev)
	if tpPct <= 0 {
		tpPct = round2(slPct * 2.0)
	}

	short := payload.Direction == SideShort
	if openPos.StopLoss > 0 {
		payload.StopLoss = round2(openPos.StopLoss)
		if entry > 0 {
			slPct = mathAbsPct(openPos.StopLoss, entry)
		}
	} else if entry > 0 {
		if short {
			payload.StopLoss = round2(entry * (1.0 + slPct/100.0))
		} else {
			payload.StopLoss = round2(entry * (1.0 - slPct/100.0))
		}
	}
	if openPos.TakeProfit > 0 {
		payload.TakeProfit = round2(openPos.TakeProfit)
		if entry > 0 {
			tpPct = mathAbsPct(openPos.TakeProfit, entry)
		}
	} else if entry > 0 {
		if short {
			payload.TakeProfit = round2(entry * (1.0 - tpPct/100.0))
		} else {
			payload.TakeProfit = round2(entry * (1.0 + tpPct/100.0))
		}
	}
	payload.SLPct = slPct
	payload.TPPct = tpPct

	if an != nil && an.Score >= 65 {
		payload.Score = an.Score
	} else {
		payload.Score = 80
	}
	payload.Reason = fmt.Sprintf("Espelhando posição XAUUSD %s aberta no Trader Bot", payload.Direction)
}

func mathAbsPct(price, entry float64) float64 {
	if entry <= 0 {
		return 0
	}
	pct := (price/entry - 1) * 100
	if pct < 0 {
		pct = -pct
	}
	return pct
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
		ForexClosed:     isForexMarketClosed(e.currentTime().Unix()),
		LastUpdate:      lastUpd,
		HasOpenPosition: hasPos,
		OpenSide:        openSide,
		EAFile:          "mt5/TraderBotXAUUSD.mq5",
		PaperMode:       true,
	}
}

func registerMT5Routes(mux *http.ServeMux, desk *Desk) {
	mux.HandleFunc("/api/mt5/signal", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, desk.mt5Engine().BuildMT5Signal())
	})
	mux.HandleFunc("/api/mt5/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, desk.mt5Engine().BuildMT5Status())
	})
}
