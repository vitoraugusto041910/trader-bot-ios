package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

func parsePumpQuery(raw string) (string, error) {
	q := strings.TrimSpace(raw)
	if q == "" {
		return "", fmt.Errorf("cole o mint ou o link da pump.fun")
	}
	if strings.Contains(q, "pump.fun/") {
		if !strings.Contains(q, "://") {
			q = "https://" + q
		}
		u, err := url.Parse(q)
		if err != nil {
			return "", fmt.Errorf("link pump.fun inválido")
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		for i, part := range parts {
			if (part == "coin" || part == "coins") && i+1 < len(parts) {
				q = parts[i+1]
				break
			}
		}
	}
	q = strings.TrimSpace(q)
	if !looksLikeMint(q) {
		return "", fmt.Errorf("informe um mint Solana ou um link pump.fun/coin/...")
	}
	return q, nil
}

func pumpStageOf(dexID string, liquidity float64) string {
	id := strings.ToLower(dexID)
	if id == "pumpswap" || liquidity >= 10000 {
		return "graduated"
	}
	return "curve"
}

func curvePct(mcap float64) float64 {
	pct := mcap / 690
	if pct > 99 {
		pct = 99
	}
	if pct < 0 {
		pct = 0
	}
	return pct
}

func mintLooksPump(mint string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(mint)), "pump")
}

func (c *DexScreenerClient) LookupPumpMint(ctx context.Context, mint string) (DexCandidate, error) {
	pairs, err := c.fetchPairs(ctx, []string{mint})
	if err != nil {
		return DexCandidate{}, err
	}
	var best dexPair
	found := false
	for _, p := range pairs {
		if p.ChainID != "solana" || p.BaseToken.Address != mint {
			continue
		}
		id := strings.ToLower(p.DexID)
		if id != "pumpfun" && id != "pumpswap" {
			continue
		}
		if !found || p.Liquidity.USD > best.Liquidity.USD {
			best = p
			found = true
		}
	}
	if !found {
		return DexCandidate{}, fmt.Errorf("esse mint não aparece como pump.fun ou PumpSwap")
	}
	cand := candidateFromPair(best)
	cand.Venue = "pump.fun"
	cand.Stage = pumpStageOf(best.DexID, best.Liquidity.USD)
	cand.CurvePct = curvePct(cand.MarketCapUSD)
	rug := c.RugSummary(ctx, cand.Mint)
	cand.RugStatus = rug.Level
	cand.RugLabel = rug.Label
	return cand, nil
}

func (e *Engine) WatchPumpQuery(ctx context.Context, query string) (DexCandidate, error) {
	mint, err := parsePumpQuery(query)
	if err != nil {
		return DexCandidate{}, err
	}
	cand, err := e.dexClient().LookupPumpMint(ctx, mint)
	if err != nil {
		return DexCandidate{}, err
	}
	e.mu.Lock()
	if core, ok := findTokenByMint(cand.Mint); ok {
		e.mu.Unlock()
		return cand, fmt.Errorf("%s já está na lista principal", core.Symbol)
	}
	cand.Symbol = e.uniqueSymbolLocked(cand.Symbol, cand.Mint)
	cand.Watched = true
	tok := candidateToken(cand)
	tok.Venue = "pump.fun"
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
	target := tok
	e.selectedAsset = &target
	if ps := e.pairs[tok.Symbol]; ps != nil && len(ps.Candles) == 0 {
		ps.ChartError = "WebSocket 1s conectando para $" + tok.Symbol
	}
	stage := "curva"
	if cand.Stage == "graduated" {
		stage = "graduada"
	}
	e.pushFeedLocked("SCAN", "$"+cand.Symbol, fmt.Sprintf("pump.fun: %s · %s · mcap $%.0f · curva %.0f%% · %s", cand.Symbol, stage, cand.MarketCapUSD, cand.CurvePct, cand.RugLabel), "OK", "blue")
	e.saveStateLocked()
	paper := !e.realModeLocked()
	armLivePaper := paper && normalizeProfile(e.profile) == ProfileSuperRisk
	if armLivePaper {
		e.paperWSArmed = true
	}
	running := e.running
	e.mu.Unlock()

	if paper && !armLivePaper {
		e.Start()
	} else if running {
		select {
		case e.wakeCh <- struct{}{}:
		default:
		}
	}
	return cand, nil
}

func (e *Engine) migratePumpWatchLocked() {
	for i, tok := range e.watchedTokens {
		meta := e.dexMeta[tok.Symbol]
		pump := tok.Venue == "pump.fun" || meta.Venue == "pump.fun" || mintLooksPump(tok.Mint)
		if !pump {
			continue
		}
		tok.Venue = "pump.fun"
		e.watchedTokens[i] = tok
		meta.Venue = "pump.fun"
		if meta.Stage == "" {
			meta.Stage = pumpStageOf("", meta.LiquidityUSD)
		}
		e.dexMeta[tok.Symbol] = meta
	}
}
