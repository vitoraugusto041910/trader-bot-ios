package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

func (e *Engine) capitalConfiguredLocked() bool {
	return normalizeCapitalConfig(e.capitalCfg).configured()
}

func (e *Engine) capitalExecutesLocked() bool {
	cfg := normalizeCapitalConfig(e.capitalCfg)
	return e.realModeLocked() && cfg.LiveEnabled && cfg.configured()
}

func (e *Engine) realBrokerReadyLocked() bool {
	return e.capitalConfiguredLocked() || e.mexcConfiguredLocked() || phantomWallet.ready()
}

func (e *Engine) capitalClientSnapshotLocked() *CapitalClient {
	cfg := normalizeCapitalConfig(e.capitalCfg)
	base := capitalBaseURL(cfg.Demo)
	var hc *http.Client
	if e.capitalClient != nil {
		if e.capitalClient.BaseURL != "" {
			base = e.capitalClient.BaseURL
		}
		hc = e.capitalClient.HTTPClient
	}
	client := NewCapitalClient(cfg)
	client.BaseURL = base
	if hc != nil {
		client.HTTPClient = hc
	}
	if e.capitalClient != nil {
		e.capitalClient.mu.Lock()
		client.cst = e.capitalClient.cst
		client.security = e.capitalClient.security
		client.sessionAt = e.capitalClient.sessionAt
		e.capitalClient.mu.Unlock()
	}
	return client
}

func (e *Engine) rememberCapitalSession(client *CapitalClient) {
	if e.capitalClient == nil || client == nil {
		e.capitalClient = client
		return
	}
	client.mu.Lock()
	e.capitalClient.cst = client.cst
	e.capitalClient.security = client.security
	e.capitalClient.sessionAt = client.sessionAt
	client.mu.Unlock()
}

func (e *Engine) pushCapitalLogLocked(level, msg string) {
	e.capitalLogs = append(e.capitalLogs, MEXCLogEntry{TS: nowUnix(), Level: level, Message: msg})
	if len(e.capitalLogs) > capitalLogCap {
		e.capitalLogs = e.capitalLogs[len(e.capitalLogs)-capitalLogCap:]
	}
	tone := "blue"
	if level == "error" {
		tone = "red"
		e.capitalLastError = msg
	} else if level == "ok" {
		tone = "green"
		e.capitalLastError = ""
	}
	e.pushFeedLocked("CAPITAL", "XAUUSD", msg, strings.ToUpper(level), tone)
}

func (e *Engine) capitalStatusLocked() CapitalStatus {
	cfg := normalizeCapitalConfig(e.capitalCfg)
	logs := e.capitalLogs
	if logs == nil {
		logs = []MEXCLogEntry{}
	}
	if len(logs) > 8 {
		logs = logs[len(logs)-8:]
	}
	cp := make([]MEXCLogEntry, len(logs))
	copy(cp, logs)
	return CapitalStatus{
		Configured:    cfg.configured(),
		LiveEnabled:   cfg.LiveEnabled && cfg.configured(),
		Demo:          cfg.Demo,
		Epic:          cfg.Epic,
		Connected:     e.capitalConnected,
		Available:     e.capitalAvailable,
		Balance:       e.capitalBalance,
		Equity:        e.capitalEquity,
		Currency:      e.capitalCurrency,
		MinDealSize:   e.capitalMinDeal,
		SizeStep:      e.capitalSizeStep,
		Leverage:      e.capitalLeverage,
		Bid:           e.capitalBid,
		Offer:         e.capitalOffer,
		MarketStatus:  e.capitalMarketStatus,
		OpenPositions: e.capitalOpenCount,
		LastError:     e.capitalLastError,
		LastSyncAt:    e.capitalLastSyncAt,
		HasAPIKey:     cfg.APIKey != "",
		HasPassword:   cfg.Password != "",
		APIKeyTail:    maskAPIKeyTail(cfg.APIKey),
		Identifier:    cfg.Identifier,
		MarginPct:     cfg.MarginPct,
		Logs:          cp,
	}
}

func (e *Engine) CapitalStatus() CapitalStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.capitalStatusLocked()
}

func (e *Engine) SaveCapitalConfig(in CapitalConfig) CapitalStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := e.capitalCfg
	if strings.TrimSpace(in.APIKey) != "" {
		next.APIKey = strings.TrimSpace(in.APIKey)
	}
	if strings.TrimSpace(in.Identifier) != "" {
		next.Identifier = strings.TrimSpace(in.Identifier)
	}
	if strings.TrimSpace(in.Password) != "" {
		next.Password = strings.TrimSpace(in.Password)
	}
	if strings.TrimSpace(in.Epic) != "" {
		next.Epic = in.Epic
	}
	next.Demo = in.Demo
	next.LiveEnabled = in.LiveEnabled
	if in.MarginPct > 0 {
		next.MarginPct = in.MarginPct
	}
	e.capitalCfg = normalizeCapitalConfig(next)
	e.capitalClient = NewCapitalClient(e.capitalCfg)
	mode := "DEMO"
	if !e.capitalCfg.Demo {
		mode = "LIVE"
	}
	exec := "execução desligada"
	if e.capitalCfg.LiveEnabled {
		exec = "execução ligada"
	}
	e.pushCapitalLogLocked("ok", fmt.Sprintf("Capital.com salva · %s · %s · %s · margem %.0f%%", mode, e.capitalCfg.Epic, exec, e.capitalCfg.MarginPct))
	e.saveStateLocked()
	return e.capitalStatusLocked()
}

func (e *Engine) TestCapital(ctx context.Context) (CapitalStatus, error) {
	e.mu.Lock()
	client := e.capitalClientSnapshotLocked()
	epic := normalizeCapitalConfig(e.capitalCfg).Epic
	configured := e.capitalConfiguredLocked()
	e.mu.Unlock()
	if !configured {
		return e.CapitalStatus(), fmt.Errorf("salve API Key, e-mail e senha da Capital.com antes de testar")
	}
	acc, err := client.Accounts(ctx)
	var market CapitalMarket
	if err == nil {
		market, err = client.Market(ctx, epic)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rememberCapitalSession(client)
	e.capitalLastSyncAt = nowUnix()
	if err != nil {
		e.capitalConnected = false
		e.pushCapitalLogLocked("error", "Teste Capital.com falhou: "+err.Error())
		e.saveStateLocked()
		return e.capitalStatusLocked(), err
	}
	e.noteCapitalAccountLocked(acc)
	e.noteCapitalMarketLocked(market)
	e.capitalConnected = true
	e.pushCapitalLogLocked("ok", fmt.Sprintf("Capital.com ok · saldo $%.2f %s · lote mín %.4f · alavancagem 1:%.0f · %s", acc.Equity, acc.Currency, market.MinDealSize, market.Leverage, market.MarketStatus))
	e.saveStateLocked()
	return e.capitalStatusLocked(), nil
}

func (e *Engine) noteCapitalAccountLocked(acc CapitalAccount) {
	e.capitalAvailable = acc.Available
	e.capitalBalance = acc.Balance
	e.capitalEquity = acc.Equity
	e.capitalCurrency = acc.Currency
	if e.realModeLocked() && (e.capitalCfg.LiveEnabled || !e.mexcConfiguredLocked()) {
		if capitalBaselineMismatch(e.realStartUSD, acc.Equity) {
			e.realStartUSD = acc.Equity
			e.realDayKey = localDayKey(profitNow())
		}
		e.noteRealEquityLocked(acc.Equity)
	}
}

func capitalBaselineMismatch(start, equity float64) bool {
	if start <= 0 || equity <= 0 {
		return false
	}
	ratio := equity / start
	return ratio >= 3 || ratio <= 1.0/3.0
}

func (e *Engine) applyCapitalFill(posID string, fill float64) (float64, float64) {
	if fill <= 0 {
		return 0, 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.positions {
		pos := &e.positions[i]
		if pos.ID != posID && !(posID == "" && pos.Symbol == "XAUUSD") {
			continue
		}
		slPct, tpPct := 0.0, 0.0
		if pos.EntryPrice > 0 {
			slPct = math.Abs(pos.EntryPrice-pos.StopLoss) / pos.EntryPrice * 100
			if pos.TakeProfit > 0 {
				tpPct = math.Abs(pos.TakeProfit-pos.EntryPrice) / pos.EntryPrice * 100
			}
		}
		pos.EntryPrice = fill
		pos.CurrentPrice = fill
		pos.PeakPrice = fill
		if pos.NormalizedSide() == SideShort {
			if slPct > 0 {
				pos.StopLoss = fill * (1 + slPct/100)
			}
			if tpPct > 0 {
				pos.TakeProfit = fill * (1 - tpPct/100)
			}
		} else {
			if slPct > 0 {
				pos.StopLoss = fill * (1 - slPct/100)
			}
			if tpPct > 0 {
				pos.TakeProfit = fill * (1 + tpPct/100)
			}
		}
		return pos.StopLoss, pos.TakeProfit
	}
	return 0, 0
}

func (e *Engine) noteCapitalMarketLocked(m CapitalMarket) {
	e.capitalMinDeal = m.MinDealSize
	e.capitalSizeStep = m.SizeStep
	e.capitalLeverage = m.Leverage
	e.capitalBid = m.Bid
	e.capitalOffer = m.Offer
	e.capitalMarketStatus = m.MarketStatus
}

func (e *Engine) refreshCapitalBalance(force bool) {
	e.mu.Lock()
	if !e.realModeLocked() || !e.capitalConfiguredLocked() {
		e.mu.Unlock()
		return
	}
	if !force && e.capitalLastSyncAt > 0 && time.Since(time.Unix(e.capitalLastSyncAt, 0)) < 20*time.Second {
		e.mu.Unlock()
		return
	}
	client := e.capitalClientSnapshotLocked()
	e.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	acc, err := client.Accounts(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rememberCapitalSession(client)
	e.capitalLastSyncAt = nowUnix()
	if err != nil {
		e.capitalLastError = err.Error()
		return
	}
	e.capitalConnected = true
	e.noteCapitalAccountLocked(acc)
	e.saveStateLocked()
}

func (e *Engine) CloseCapital(ctx context.Context) (int, error) {
	e.mu.Lock()
	client := e.capitalClientSnapshotLocked()
	epic := normalizeCapitalConfig(e.capitalCfg).Epic
	configured := e.capitalConfiguredLocked()
	e.mu.Unlock()
	if !configured {
		return 0, fmt.Errorf("salve as credenciais da Capital.com antes de fechar")
	}
	n, err := client.CloseEpic(ctx, epic)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rememberCapitalSession(client)
	e.capitalLastSyncAt = nowUnix()
	if err != nil {
		e.pushCapitalLogLocked("error", "Falha ao fechar na Capital.com: "+err.Error())
		e.saveStateLocked()
		return n, err
	}
	e.capitalOpenCount = 0
	e.pushCapitalLogLocked("ok", fmt.Sprintf("Posições Capital.com fechadas: %d", n))
	e.saveStateLocked()
	return n, nil
}

func (e *Engine) mirrorCapitalOpen(pos Position) {
	e.mu.RLock()
	live := e.capitalExecutesLocked()
	client := e.capitalClientSnapshotLocked()
	cfg := normalizeCapitalConfig(e.capitalCfg)
	e.mu.RUnlock()
	if !live || client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		acc, err := client.Accounts(ctx)
		if err != nil {
			e.finishCapitalMirror(client, false, "Abertura Capital.com bloqueada: "+err.Error())
			return
		}
		epic := cfg.Epic
		if pos.Epic != "" {
			epic = pos.Epic
		}
		market, err := client.Market(ctx, epic)
		if err != nil {
			e.finishCapitalMirror(client, false, "Mercado Capital.com indisponível: "+err.Error())
			return
		}
		price := market.Offer
		if pos.NormalizedSide() == SideShort {
			price = market.Bid
		}
		if price <= 0 {
			price = pos.EntryPrice
		}
		bal := acc.Available
		if bal <= 0 {
			bal = acc.Equity
		}
		size := capitalOrderSize(bal, cfg.MarginPct, market.Leverage, price, market.MinDealSize, market.SizeStep)
		ref, err := client.OpenPosition(ctx, epic, pos.NormalizedSide(), size, pos.StopLoss, pos.TakeProfit)
		if err != nil {
			e.finishCapitalMirror(client, false, "Falha ao abrir na Capital.com: "+err.Error())
			return
		}
		conf, err := client.Confirm(ctx, ref)
		if err != nil {
			e.finishCapitalMirror(client, false, "Capital.com não confirmou a ordem: "+err.Error()+" · ref "+ref)
			return
		}
		fill := conf.Level
		if fill <= 0 {
			fill = price
		}
		sl, tp := e.applyCapitalFill(pos.ID, fill)
		if conf.DealID != "" && (sl > 0 || tp > 0) {
			_ = client.UpdatePositionStops(ctx, conf.DealID, sl, tp)
		}
		e.mu.Lock()
		e.rememberCapitalSession(client)
		e.noteCapitalAccountLocked(acc)
		e.noteCapitalMarketLocked(market)
		e.capitalOpenCount++
		e.capitalConnected = true
		e.pushCapitalLogLocked("ok", fmt.Sprintf("Capital.com %s %s · fill %.2f · tamanho %.4f · SL %.2f · TP %.2f · deal %s", pos.NormalizedSide(), epic, fill, size, sl, tp, conf.DealID))
		e.saveStateLocked()
		e.mu.Unlock()
	}()
}

func (e *Engine) mirrorCapitalClose() {
	e.mu.RLock()
	live := e.capitalExecutesLocked()
	e.mu.RUnlock()
	if !live {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := e.CloseCapital(ctx); err != nil {
			return
		}
	}()
}

func (e *Engine) finishCapitalMirror(client *CapitalClient, ok bool, msg string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rememberCapitalSession(client)
	level := "error"
	if ok {
		level = "ok"
	}
	e.pushCapitalLogLocked(level, msg)
	e.saveStateLocked()
}

func (d *Desk) SaveCapitalConfig(in CapitalConfig) CapitalStatus {
	st := d.real.SaveCapitalConfig(in)
	d.paper.mu.Lock()
	d.paper.capitalCfg = d.real.capitalCfg
	d.paper.capitalCfg.LiveEnabled = false
	d.paper.capitalClient = NewCapitalClient(d.paper.capitalCfg)
	d.paper.saveStateLocked()
	d.paper.mu.Unlock()
	d.syncCapitalFeed()
	return st
}

func registerCapitalRoutes(mux *http.ServeMux, desk *Desk) {
	mux.HandleFunc("/api/capital/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusOK, desk.real.CapitalStatus())
	})
	mux.HandleFunc("/api/capital/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			APIKey      string   `json:"api_key"`
			Identifier  string   `json:"identifier"`
			Password    string   `json:"password"`
			Epic        string   `json:"epic"`
			Demo        *bool    `json:"demo"`
			LiveEnabled *bool    `json:"live_enabled"`
			MarginPct   *float64 `json:"margin_pct"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido: " + err.Error()})
			return
		}
		cfg := CapitalConfig{APIKey: body.APIKey, Identifier: body.Identifier, Password: body.Password, Epic: body.Epic, Demo: true}
		if body.Demo != nil {
			cfg.Demo = *body.Demo
		} else {
			cfg.Demo = desk.real.CapitalStatus().Demo
		}
		if body.LiveEnabled != nil {
			cfg.LiveEnabled = *body.LiveEnabled
		} else {
			cfg.LiveEnabled = desk.real.CapitalStatus().LiveEnabled
		}
		if body.MarginPct != nil {
			cfg.MarginPct = *body.MarginPct
		}
		writeJSON(w, http.StatusOK, desk.SaveCapitalConfig(cfg))
	})
	mux.HandleFunc("/api/capital/test", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		st, err := desk.real.TestCapital(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "capital": st})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("/api/capital/close", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		n, err := desk.real.CloseCapital(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "closed": n, "capital": desk.real.CapitalStatus()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"closed": n, "capital": desk.real.CapitalStatus()})
	})
}
