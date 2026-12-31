package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

func (e *Engine) phantomOpen(tok TokenConfig, strategy, reason string, slPct, tpPct, trailAct, trailDist float64, maxHoldMin int, fallbackSpot float64) (*Position, error) {
	if !phantomWallet.ready() {
		return nil, fmt.Errorf("Operação Real de memecoin exige a carteira dedicada da Phantom")
	}
	cfg := phantomWallet.status()
	e.mu.RLock()
	open := 0
	for _, p := range e.positions {
		if !p.IsForex() {
			open++
		}
	}
	e.mu.RUnlock()
	if open >= cfg.MaxPositions {
		return nil, fmt.Errorf("limite de posições memecoin reais atingido")
	}
	bal, err := phantomWallet.solBalance()
	if err != nil {
		return nil, err
	}
	if bal < cfg.MaxSOL+cfg.ReserveSOL {
		return nil, fmt.Errorf("SOL insuficiente: reserve %.2f SOL para taxas", cfg.ReserveSOL)
	}
	lamports := int64(cfg.MaxSOL * 1e9)
	sig, quote, err := phantomWallet.swap(solMint, tok.Mint, lamports)
	if err != nil {
		return nil, err
	}
	outRaw, _ := strconv.ParseFloat(fmt.Sprint(quote["outAmount"]), 64)
	decimals := tok.Decimals
	if decimals <= 0 {
		decimals = 6
	}
	qty := outRaw / pow10(decimals)
	if raw, balErr := phantomWallet.tokenRawAmount(tok.Mint); balErr == nil && raw > 0 {
		qty = float64(raw) / pow10(decimals)
	}
	px := fallbackSpot
	if qty > 0 && fallbackSpot <= 0 {
		px = 0
	}
	if px <= 0 {
		px = fallbackSpot
	}
	costUSD := cfg.MaxSOL * solUSD()
	if px <= 0 && qty > 0 {
		px = costUSD / qty
	}
	sl := px * (1 - slPct/100)
	tp := 0.0
	if tpPct > 0 {
		tp = px * (1 + tpPct/100)
	}
	pos := Position{
		ID: e.nextID("pos"), Symbol: tok.Symbol, Mint: tok.Mint, Decimals: decimals,
		Side: SideLong, AssetClass: AssetClassSolana, Leverage: 1, NotionalUSD: costUSD,
		Qty: qty, EntryPrice: px, CurrentPrice: px, PeakPrice: px, CostUSD: costUSD,
		StopLoss: sl, TakeProfit: tp, TrailActPct: trailAct, TrailDistPct: trailDist,
		MaxHoldMin: maxHoldMin, OpenedAt: nowUnix(), Strategy: strategy,
		Route: "Phantom " + sig, Reason: reason, TroughPrice: px,
	}
	if hit, ok := strongestNews(recentNewsFor(e.cryptoNewsSnapshot(), tok.Symbol, time.Now())); ok {
		pos.NewsImpact = hit.Impact
		pos.NewsHeadline = hit.Title
	}
	if ps, ok := e.pairs[tok.Symbol]; ok {
		pos.EntrySnap = snapshotFromPair(ps, px)
	}
	e.mu.Lock()
	e.positions = append(e.positions, pos)
	e.counters.Trades++
	e.banner = BannerState{Kind: "buy", Text: "✔ COMPRA real " + tok.Symbol + " · Phantom · " + sig, TS: nowUnix()}
	e.pushFeedLocked("BUY", "$"+tok.Symbol, reason+" · Phantom "+sig, fmt.Sprintf("%.3f SOL", cfg.MaxSOL), "green")
	e.saveStateLocked()
	e.mu.Unlock()
	return &pos, nil
}

func (e *Engine) phantomClose(pos Position, exitReason string, fallbackSpot float64) (*TradeRecord, error) {
	rawAmount, err := phantomWallet.tokenRawAmount(pos.Mint)
	if err != nil {
		return nil, err
	}
	if rawAmount <= 0 {
		return nil, fmt.Errorf("a carteira não tem saldo desse token para vender")
	}
	sig, _, err := phantomWallet.swap(pos.Mint, solMint, rawAmount)
	if err != nil {
		return nil, err
	}
	exitPx := fallbackSpot
	if exitPx <= 0 {
		exitPx = pos.CurrentPrice
	}
	pnl := (exitPx - pos.EntryPrice) * pos.Qty
	tr := TradeRecord{
		ID: e.nextID("tr"), Symbol: pos.Symbol, Side: "SELL", Strategy: pos.Strategy,
		EntryPrice: pos.EntryPrice, ExitPrice: exitPx, CostUSD: pos.CostUSD,
		ProceedsUSD: pos.CostUSD + pnl, PnLUSD: pnl, ExitReason: exitReason,
		Route: "Phantom " + sig, OpenedAt: pos.OpenedAt, ClosedAt: nowUnix(),
	}
	e.mu.Lock()
	kept := e.positions[:0]
	for _, p := range e.positions {
		if p.ID != pos.ID {
			kept = append(kept, p)
		}
	}
	e.positions = kept
	e.trades = append([]TradeRecord{tr}, e.trades...)
	e.appendJournalLocked(tr, pos)
	e.banner = BannerState{Kind: "sell", Text: exitReason + " " + pos.Symbol + " · Phantom · " + sig, TS: nowUnix()}
	e.pushFeedLocked("SELL", "$"+pos.Symbol, exitReason+" · "+sig, fmt.Sprintf("%+.2f", pnl), "green")
	e.saveStateLocked()
	e.mu.Unlock()
	return &tr, nil
}

func (p *phantomRuntime) tokenRawAmount(mint string) (int64, error) {
	cfg := p.status()
	raw, err := p.rpc("getTokenAccountsByOwner", []any{
		cfg.PublicKey,
		map[string]any{"mint": mint},
		map[string]any{"encoding": "jsonParsed"},
	})
	if err != nil {
		return 0, err
	}
	var parsed struct {
		Value []struct {
			Account struct {
				Data struct {
					Parsed struct {
						Info struct {
							TokenAmount struct {
								Amount string `json:"amount"`
							} `json:"tokenAmount"`
						} `json:"info"`
					} `json:"parsed"`
				} `json:"data"`
			} `json:"account"`
		} `json:"value"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return 0, fmt.Errorf("saldo do token inválido")
	}
	var total int64
	for _, row := range parsed.Value {
		n, _ := strconv.ParseInt(row.Account.Data.Parsed.Info.TokenAmount.Amount, 10, 64)
		total += n
	}
	return total, nil
}

func solUSD() float64 {
	resp, err := http.Get("https://lite-api.jup.ag/price/v3?ids=" + solMint)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var parsed map[string]struct {
		USDPrice float64 `json:"usdPrice"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) != nil {
		return 0
	}
	return parsed[solMint].USDPrice
}

func pow10(n int) float64 {
	v := 1.0
	for i := 0; i < n; i++ {
		v *= 10
	}
	return v
}

func registerPhantomRoutes(mux *http.ServeMux, desk *Desk) {
	mux.HandleFunc("/api/phantom/status", func(w http.ResponseWriter, r *http.Request) {
		st := phantomWallet.status()
		bal, _ := phantomWallet.solBalance()
		writeJSON(w, http.StatusOK, map[string]any{"wallet": st, "sol": bal})
	})
	mux.HandleFunc("/api/phantom/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Secret string `json:"secret"`
			PhantomConfig
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var err error
		if body.Secret != "" {
			err = phantomWallet.importSecret(body.Secret, body.PhantomConfig)
		} else {
			err = phantomWallet.updateSettings(body.PhantomConfig)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, phantomWallet.status())
	})
	mux.HandleFunc("/api/phantom/remove", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		_ = phantomWallet.remove()
		writeJSON(w, http.StatusOK, phantomWallet.status())
	})
	mux.HandleFunc("/api/phantom/sell-all", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		closed := 0
		desk.real.mu.RLock()
		ids := make([]string, 0, len(desk.real.positions))
		for _, p := range desk.real.positions {
			if !p.IsForex() {
				ids = append(ids, p.ID)
			}
		}
		desk.real.mu.RUnlock()
		for _, id := range ids {
			if _, err := desk.real.executeClose(id, "VENDER TUDO", 0); err == nil {
				closed++
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"closed": closed})
	})
}
