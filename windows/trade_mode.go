package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const (
	TradeModePaper = "paper"
	TradeModeReal  = "real"
	realBalanceTTL = 20 * time.Second
)

func normalizeTradeMode(mode string) string {
	if mode == TradeModeReal {
		return TradeModeReal
	}
	return TradeModePaper
}

func (e *Engine) realModeLocked() bool {
	return e.tradeMode == TradeModeReal
}

func (e *Engine) balanceEditBlocked() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.realModeLocked()
}

func (e *Engine) mexcConfiguredLocked() bool {
	return e.mexcCfg.APIKey != "" && e.mexcCfg.SecretKey != ""
}

// SetTradeMode switches Simulação / Operação Real. Real mode requires MEXC keys
// and turns live MEXC execution on. Paper mode turns live execution off.
func (e *Engine) SetTradeMode(mode string) error {
	mode = normalizeTradeMode(mode)
	e.mu.Lock()
	if mode == TradeModeReal && !e.realBrokerReadyLocked() {
		e.tradeMode = TradeModePaper
		e.mexcCfg.LiveEnabled = false
		e.saveStateLocked()
		e.mu.Unlock()
		return fmt.Errorf("configure a Capital.com ou a MEXC antes de usar Operação Real")
	}
	e.tradeMode = mode
	e.mexcCfg.LiveEnabled = mode == TradeModeReal && e.mexcConfiguredLocked() && !e.capitalCfg.LiveEnabled
	if mode == TradeModeReal {
		e.banner = BannerState{Kind: "scan", Text: "Operação Real · saldo e ordens no broker ativo", TS: nowUnix()}
	} else {
		e.banner = BannerState{Kind: "scan", Text: "Simulação PAPER · saldo fictício", TS: nowUnix()}
	}
	e.saveStateLocked()
	e.mu.Unlock()
	if mode == TradeModeReal {
		e.refreshRealBalance(true)
	}
	return nil
}

func (e *Engine) noteRealEquityLocked(equity float64) {
	if equity <= 0 {
		return
	}
	today := localDayKey(profitNow())
	e.realEquityUSD = equity
	e.mexcEquity = equity
	if e.realDayKey != today || e.realStartUSD <= 0 {
		e.realDayKey = today
		e.realStartUSD = equity
	}
	e.realBalanceAt = time.Now()
}

func (e *Engine) refreshRealBalance(force bool) {
	e.mu.Lock()
	if e.realModeLocked() && e.capitalConfiguredLocked() && (e.capitalCfg.LiveEnabled || !e.mexcConfiguredLocked()) {
		e.mu.Unlock()
		e.refreshCapitalBalance(force)
		return
	}
	if !e.realModeLocked() || !e.mexcConfiguredLocked() {
		e.mu.Unlock()
		return
	}
	if !force && !e.realBalanceAt.IsZero() && time.Since(e.realBalanceAt) < realBalanceTTL {
		e.mu.Unlock()
		return
	}
	client := e.clientSnapshotLocked()
	e.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	avail, equity, err := client.getUSDT(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.mexcLastError = err.Error()
		return
	}
	e.mexcAvailable = avail
	e.noteRealEquityLocked(equity)
	e.mexcConnected = true
	e.saveStateLocked()
}

func (e *Engine) realPnLLocked() float64 {
	if e.realStartUSD <= 0 {
		return 0
	}
	return e.realEquityUSD - e.realStartUSD
}

func registerTradeModeRoutes(mux *http.ServeMux, desk *Desk) {
	mux.HandleFunc("/api/trade-mode", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido: " + err.Error()})
			return
		}
		if err := desk.SetView(body.Mode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})
}
