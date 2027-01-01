package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (e *Engine) watchedCandidatesLocked() []DexCandidate {
	out := make([]DexCandidate, 0, len(e.watchedTokens))
	for _, t := range e.watchedTokens {
		if m, ok := e.dexMeta[t.Symbol]; ok {
			out = append(out, m)
		}
	}
	return out
}

func (e *Engine) dexClient() *DexScreenerClient {
	if e.dex == nil {
		e.dex = NewDexScreenerClient()
	}
	return e.dex
}

func candidateToken(c DexCandidate) TokenConfig {
	dec := c.Decimals
	if dec <= 0 {
		dec = 6
	}
	return TokenConfig{
		Symbol:     c.Symbol,
		Mint:       c.Mint,
		Decimals:   dec,
		Pool:       c.PairAddress,
		Group:      "memecoins",
		AssetClass: AssetClassSolana,
		Venue:      c.Venue,
	}
}

func (e *Engine) lookupTokenLocked(sym string) (TokenConfig, bool) {
	if tok, ok := findToken(sym); ok {
		return tok, true
	}
	for _, spec := range capitalWatchlist {
		if spec.Symbol == sym || spec.Epic == sym {
			return capitalToken(spec), true
		}
	}
	for _, t := range e.dynTokens {
		if t.Symbol == sym {
			return t, true
		}
	}
	for _, t := range e.watchedTokens {
		if t.Symbol == sym {
			return t, true
		}
	}
	return TokenConfig{}, false
}

func (e *Engine) lookupToken(sym string) (TokenConfig, bool) {
	if tok, ok := findToken(sym); ok {
		return tok, true
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.lookupTokenLocked(sym)
}

func (e *Engine) heldSymbolsLocked() map[string]bool {
	held := map[string]bool{}
	for _, p := range e.positions {
		held[p.Symbol] = true
	}
	return held
}

func (e *Engine) priceTokens() []TokenConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]TokenConfig, 0, len(AllTokens)+len(e.dynTokens)+len(e.watchedTokens))
	seen := map[string]bool{}
	add := func(t TokenConfig) {
		if t.Symbol == "" || seen[t.Symbol] {
			return
		}
		seen[t.Symbol] = true
		out = append(out, t)
	}
	for _, t := range AllTokens {
		add(t)
	}
	for _, t := range e.dynTokens {
		add(t)
	}
	for _, t := range e.watchedTokens {
		add(t)
	}
	if e.selectedAsset != nil {
		add(*e.selectedAsset)
	}
	for _, spec := range capitalWatchlist {
		add(capitalToken(spec))
	}
	return out
}

func (e *Engine) universeTokensLocked() []TokenConfig {
	if e.universe == "auto" || e.universe == "all" || e.universe == "pump" {
		toks := e.radarTokensLocked()
		if e.universe != "pump" {
			return toks
		}
		out := toks[:0]
		for _, t := range toks {
			if t.Venue == "pump.fun" {
				out = append(out, t)
			}
		}
		return out
	}
	base := tokensForUniverse(e.universe)
	if e.universe != "memecoins" && e.universe != "all" {
		// Ainda assim mantém na lista qualquer memecoin dinâmica com posição aberta.
		held := e.heldSymbolsLocked()
		for _, t := range e.dynTokens {
			if held[t.Symbol] {
				base = append(base, t)
			}
		}
		return base
	}
	seen := map[string]bool{}
	out := make([]TokenConfig, 0, len(base)+len(e.dynTokens)+len(e.watchedTokens))
	for _, t := range base {
		seen[t.Symbol] = true
		out = append(out, t)
	}
	add := func(t TokenConfig) {
		if seen[t.Symbol] {
			return
		}
		seen[t.Symbol] = true
		out = append(out, t)
	}
	for _, t := range e.dynTokens {
		add(t)
	}
	for _, t := range e.watchedTokens {
		add(t)
	}
	return out
}

func (e *Engine) ensurePairLocked(tok TokenConfig, meta DexCandidate, dynamic bool) {
	ps, ok := e.pairs[tok.Symbol]
	if !ok {
		ps = &PairSnapshot{
			Symbol:     tok.Symbol,
			Mint:       tok.Mint,
			Group:      tok.Group,
			AssetClass: tok.AssetClass,
			Regime:     "Carregando",
			SignalNote: "buscando velas 1h/15m/5m...",
		}
		e.pairs[tok.Symbol] = ps
	}
	ps.Mint = tok.Mint
	ps.Pool = tok.Pool
	ps.Dynamic = dynamic
	if meta.PairAddress != "" {
		ps.Pool = meta.PairAddress
		ps.LiquidityUSD = meta.LiquidityUSD
		ps.Volume24hUSD = meta.Volume24hUSD
		ps.MarketCapUSD = meta.MarketCapUSD
		ps.Buys1h = meta.Buys1h
		ps.Sells1h = meta.Sells1h
		ps.RugStatus = meta.RugStatus
		ps.RugLabel = meta.RugLabel
		ps.DexURL = meta.DexURL
		ps.GmgnURL = meta.GmgnURL
		if meta.PriceUSD > 0 && ps.Price <= 0 {
			ps.Price = meta.PriceUSD
		}
	}
	if ps.DexURL == "" && tok.Pool != "" && !tok.IsForex() {
		ps.DexURL = "https://dexscreener.com/solana/" + tok.Pool
	}
	if ps.GmgnURL == "" && tok.Mint != "" && !tok.IsForex() {
		ps.GmgnURL = "https://gmgn.ai/sol/token/" + tok.Mint
	}
}

func (e *Engine) uniqueSymbolLocked(sym, mint string) string {
	if tok, ok := e.lookupTokenLocked(sym); !ok || tok.Mint == mint {
		return sym
	}
	suffix := mint
	if len(suffix) > 4 {
		suffix = suffix[len(suffix)-4:]
	}
	return sanitizeDexSymbol(sym+strings.ToUpper(suffix), mint)
}

// applyDexScan merges a radar result, keeping watched tokens and any open position.
func (e *Engine) applyDexScan(cands []DexCandidate, scanErr error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	held := e.heldSymbolsLocked()
	prev := map[string]TokenConfig{}
	prevMeta := map[string]DexCandidate{}
	for _, t := range e.dynTokens {
		prev[t.Symbol] = t
	}
	for sym, meta := range e.dexMeta {
		prevMeta[sym] = meta
	}
	next := make([]TokenConfig, 0, len(cands)+len(held))
	meta := map[string]DexCandidate{}
	seenMint := map[string]bool{}
	for _, c := range cands {
		if c.Mint == "" || c.PairAddress == "" || seenMint[c.Mint] {
			continue
		}
		sym := e.uniqueSymbolLocked(c.Symbol, c.Mint)
		c.Symbol = sym
		tok := candidateToken(c)
		next = append(next, tok)
		meta[sym] = c
		seenMint[c.Mint] = true
		e.ensurePairLocked(tok, c, true)
	}
	for sym, tok := range prev {
		if !held[sym] || seenMint[tok.Mint] {
			continue
		}
		next = append(next, tok)
		if m, ok := prevMeta[sym]; ok {
			meta[sym] = m
			e.ensurePairLocked(tok, m, true)
		} else {
			e.ensurePairLocked(tok, DexCandidate{}, true)
		}
		seenMint[tok.Mint] = true
	}
	e.dynTokens = next
	if e.dexMeta == nil {
		e.dexMeta = map[string]DexCandidate{}
	}
	for sym, m := range meta {
		e.dexMeta[sym] = m
	}
	e.dexRadar.Count = len(cands)
	e.dexRadar.LastScanAt = nowUnix()
	e.dexRadar.Active = scanErr == nil
	if scanErr != nil {
		e.dexRadar.LastError = scanErr.Error()
	} else {
		e.dexRadar.LastError = ""
	}
	e.dexScanAt = time.Now()
}

func (e *Engine) maybeRefreshDexRadar(force bool) {
	e.mu.RLock()
	fresh := !force && !e.dexScanAt.IsZero() && time.Since(e.dexScanAt) < dexScanTTL
	client := e.dexClient()
	e.mu.RUnlock()
	if fresh {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cands, err := client.ScanTop(ctx, force)
	if err != nil && len(cands) == 0 {
		e.mu.Lock()
		e.dexRadar.Active = false
		e.dexRadar.LastError = err.Error()
		e.dexScanAt = time.Now()
		e.mu.Unlock()
		return
	}
	e.applyDexScan(cands, err)
}

func (e *Engine) dexMetaFor(sym string) (DexCandidate, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	m, ok := e.dexMeta[sym]
	return m, ok
}

func (e *Engine) applyBuyPressure(tok TokenConfig, an ChartAnalysis, prof RiskProfile) ChartAnalysis {
	if tok.IsForex() || tok.Group == "majors" {
		return an
	}
	meta, ok := e.dexMetaFor(tok.Symbol)
	if !ok {
		return an
	}
	an.Score = buyPressureAdjust(an.Score, meta.Buys1h, meta.Sells1h)
	if an.ShouldBuy && an.Score < prof.MinBuyScore {
		an.ShouldBuy = false
		an.Verdict = VerdictWait
		an.Reason = fmt.Sprintf("Nota %d/100 após pressão de compra · %s", an.Score, an.Reason)
	}
	if meta.RugStatus == "danger" {
		an.ShouldBuy = false
		an.Verdict = VerdictAvoid
		an.Reason = "RugCheck marcou risco alto · compra automática bloqueada"
	}
	return an
}

func (e *Engine) WatchDexQuery(ctx context.Context, query string) (DexCandidate, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return DexCandidate{}, fmt.Errorf("informe um nome ou contrato")
	}
	client := e.dexClient()
	var cand DexCandidate
	var err error
	if looksLikeMint(query) {
		cand, err = client.LookupMint(ctx, query)
	} else {
		var found []DexCandidate
		found, err = client.Search(ctx, query)
		if err == nil {
			if len(found) == 0 {
				err = fmt.Errorf("nenhum token Solana encontrado")
			} else {
				cand = found[0]
			}
		}
	}
	if err != nil {
		return DexCandidate{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if core, ok := findTokenByMint(cand.Mint); ok {
		return cand, fmt.Errorf("%s já está na lista principal", core.Symbol)
	}
	cand.Symbol = e.uniqueSymbolLocked(cand.Symbol, cand.Mint)
	cand.Watched = true
	tok := candidateToken(cand)
	replaced := false
	for i, t := range e.watchedTokens {
		if t.Mint == cand.Mint {
			e.watchedTokens[i] = tok
			replaced = true
			break
		}
	}
	if !replaced {
		e.watchedTokens = append(e.watchedTokens, tok)
	}
	if e.dexMeta == nil {
		e.dexMeta = map[string]DexCandidate{}
	}
	e.dexMeta[cand.Symbol] = cand
	e.ensurePairLocked(tok, cand, true)
	e.pushFeedLocked("SCAN", "$"+cand.Symbol, "Radar DEX: observando "+cand.Symbol, "OK", "blue")
	e.saveStateLocked()
	return cand, nil
}

func findTokenByMint(mint string) (TokenConfig, bool) {
	for _, t := range AllTokens {
		if t.Mint == mint {
			return t, true
		}
	}
	return TokenConfig{}, false
}

func (e *Engine) SearchDex(ctx context.Context, query string) ([]DexCandidate, error) {
	return e.dexClient().Search(ctx, query)
}

func registerDexRoutes(mux *http.ServeMux, desk *Desk) {
	mux.HandleFunc("/api/dex/search", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		found, err := desk.Active().SearchDex(r.Context(), q)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"results": found})
	})
	mux.HandleFunc("/api/dex/watch", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Q     string `json:"q"`
			Query string `json:"query"`
			Mint  string `json:"mint"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido"})
			return
		}
		q := strings.TrimSpace(body.Q)
		if q == "" {
			q = strings.TrimSpace(body.Query)
		}
		if q == "" {
			q = strings.TrimSpace(body.Mint)
		}
		cand, err := desk.Active().WatchDexQuery(r.Context(), q)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"token": cand, "state": desk.Status()})
	})
	mux.HandleFunc("/api/pump/watch", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Q     string `json:"q"`
			Query string `json:"query"`
			Mint  string `json:"mint"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido"})
			return
		}
		q := strings.TrimSpace(body.Q)
		if q == "" {
			q = strings.TrimSpace(body.Query)
		}
		if q == "" {
			q = strings.TrimSpace(body.Mint)
		}
		cand, err := desk.Active().WatchPumpQuery(r.Context(), q)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"token": cand, "state": desk.Status()})
	})
}
