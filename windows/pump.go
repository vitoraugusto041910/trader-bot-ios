package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

type PumpSettings struct {
	SimEnabled   bool    `json:"sim_enabled"`
	RealEnabled  bool    `json:"real_enabled"`
	MaxSOL       float64 `json:"max_sol"`
	MaxPositions int     `json:"max_positions"`
	MinAgeMin    int     `json:"min_age_min"`
	SlippageBps  int     `json:"slippage_bps"`
}

type PumpCoin struct {
	Mint       string  `json:"mint"`
	Symbol     string  `json:"symbol"`
	Name       string  `json:"name"`
	Stage      string  `json:"stage"` // curve or graduated
	Progress   float64 `json:"progress"`
	MarketCap  float64 `json:"market_cap"`
	Holders    int     `json:"holders"`
	DevPct     float64 `json:"dev_pct"`
	DevSold    bool    `json:"dev_sold"`
	Top10Pct   float64 `json:"top10_pct"`
	AgeMin     float64 `json:"age_min"`
	Buyers     int     `json:"buyers"`
	VolumeUSD  float64 `json:"volume_usd"`
	Liquidity  float64 `json:"liquidity_usd"`
	Pool       string  `json:"pool"`
	MintAuth   bool    `json:"mint_auth"`
	FreezeAuth bool    `json:"freeze_auth"`
	Bundled    bool    `json:"bundled"`
	URL        string  `json:"url"`
}

func defaultPumpSettings() PumpSettings {
	return PumpSettings{SimEnabled: true, RealEnabled: false, MaxSOL: 0.03, MaxPositions: 1, MinAgeMin: 15, SlippageBps: 300}
}

func normalizePumpSettings(s PumpSettings) PumpSettings {
	d := defaultPumpSettings()
	if s.MaxSOL <= 0 {
		s.MaxSOL = d.MaxSOL
	}
	if s.MaxSOL > 0.05 {
		s.MaxSOL = 0.05
	}
	if s.MaxPositions <= 0 {
		s.MaxPositions = 1
	}
	if s.MinAgeMin <= 0 {
		s.MinAgeMin = d.MinAgeMin
	}
	if s.SlippageBps <= 0 {
		s.SlippageBps = d.SlippageBps
	}
	if !s.SimEnabled && !s.RealEnabled && s.MaxSOL == d.MaxSOL && s.MinAgeMin == d.MinAgeMin {
		s.SimEnabled = true
	}
	return s
}

var knownPumpNames = []string{"SOL", "USDC", "USDT", "BTC", "ETH", "WIF", "BONK", "JUP", "RAY", "POPCAT", "BOME", "MEW"}

func impersonatesKnown(symbol, name string) bool {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	nm := strings.ToUpper(strings.TrimSpace(name))
	for _, known := range knownPumpNames {
		if sym == known || nm == known {
			return true
		}
	}
	return false
}

func pumpProfileAllows(profile, stage string) (bool, string) {
	profile = normalizeProfile(profile)
	if stage == "curve" {
		if profile != ProfileAggressive && profile != ProfileSuperRisk {
			return false, "curva pump.fun só no Agressivo ou Super arriscado"
		}
		return true, "curva liberada no Agressivo ou Super arriscado"
	}
	if profile == ProfileConservative {
		return false, "Conservador não opera pump.fun"
	}
	return true, "graduada segue a regra DEX do perfil"
}

func pumpFilter(c PumpCoin, profile string, minAge float64) (bool, string) {
	if ok, why := pumpProfileAllows(profile, c.Stage); !ok {
		return false, why
	}
	if impersonatesKnown(c.Symbol, c.Name) {
		return false, "nome imita um token conhecido"
	}
	if c.MintAuth || c.FreezeAuth {
		return false, "mint ou freeze authority ainda ativa"
	}
	if c.DevSold {
		return false, "dev vendeu"
	}
	if c.DevPct > 8 {
		return false, fmt.Sprintf("dev ainda segura %.1f%%", c.DevPct)
	}
	if c.Top10Pct > 35 {
		return false, fmt.Sprintf("top 10 concentra %.0f%%", c.Top10Pct)
	}
	if c.Bundled {
		return false, "lançamento com bundle/sniper"
	}
	if c.AgeMin > 0 && c.AgeMin < minAge {
		return false, fmt.Sprintf("idade %.0f min abaixo do mínimo", c.AgeMin)
	}
	if c.Buyers > 0 && c.Buyers < 12 {
		return false, "poucos compradores únicos"
	}
	if c.VolumeUSD > 0 && c.VolumeUSD < 8000 {
		return false, "volume baixo"
	}
	if c.Stage == "graduated" && c.Liquidity > 0 && c.Liquidity < 50000 {
		return false, "liquidez graduada abaixo do mínimo"
	}
	return true, "passou nos filtros pump.fun"
}

func pumpSimFill(sol, price, slipPct float64) (qty, cost float64) {
	if price <= 0 {
		return 0, 0
	}
	fee := sol * 0.01
	priority := 0.00005
	spent := sol - fee - priority
	if spent < 0 {
		spent = 0
	}
	px := price * (1 + slipPct/100)
	return spent / px, sol
}

var (
	pumpMu    sync.Mutex
	pumpCoins []PumpCoin
	pumpAt    time.Time
)

func discoverPumpCoins(ctx context.Context) []PumpCoin {
	pumpMu.Lock()
	if len(pumpCoins) > 0 && time.Since(pumpAt) < 2*time.Minute {
		out := append([]PumpCoin(nil), pumpCoins...)
		pumpMu.Unlock()
		return out
	}
	pumpMu.Unlock()

	found := map[string]PumpCoin{}
	for _, q := range []string{"pumpfun", "pumpswap"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.dexscreener.com/latest/dex/search?q="+q, nil)
		if err != nil {
			continue
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			continue
		}
		var payload struct {
			Pairs []struct {
				DexID       string  `json:"dexId"`
				PairAddress string  `json:"pairAddress"`
				PairCreated int64   `json:"pairCreatedAt"`
				FDV         float64 `json:"fdv"`
				MarketCap   float64 `json:"marketCap"`
				Liquidity   struct {
					USD float64 `json:"usd"`
				} `json:"liquidity"`
				Volume struct {
					H24 float64 `json:"h24"`
				} `json:"volume"`
				Txns struct {
					H1 struct {
						Buys int `json:"buys"`
					} `json:"h1"`
				} `json:"txns"`
				BaseToken struct {
					Address string `json:"address"`
					Symbol  string `json:"symbol"`
					Name    string `json:"name"`
				} `json:"baseToken"`
			} `json:"pairs"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&payload)
		resp.Body.Close()
		for _, p := range payload.Pairs {
			if p.DexID != "pumpfun" && p.DexID != "pumpswap" {
				continue
			}
			stage := "curve"
			if p.DexID == "pumpswap" || p.Liquidity.USD >= 10000 {
				stage = "graduated"
			}
			age := 0.0
			if p.PairCreated > 0 {
				age = time.Since(time.UnixMilli(p.PairCreated)).Minutes()
			}
			mc := p.MarketCap
			if mc <= 0 {
				mc = p.FDV
			}
			found[p.BaseToken.Address] = PumpCoin{
				Mint: p.BaseToken.Address, Symbol: strings.ToUpper(p.BaseToken.Symbol), Name: p.BaseToken.Name,
				Stage: stage, MarketCap: mc, AgeMin: age, Buyers: p.Txns.H1.Buys, VolumeUSD: p.Volume.H24,
				Liquidity: p.Liquidity.USD, Pool: p.PairAddress, URL: "https://pump.fun/coin/" + p.BaseToken.Address,
			}
		}
	}
	out := make([]PumpCoin, 0, len(found))
	for _, c := range found {
		out = append(out, enrichPumpRug(ctx, c))
	}
	pumpMu.Lock()
	pumpCoins = out
	pumpAt = time.Now()
	pumpMu.Unlock()
	return out
}

func enrichPumpRug(ctx context.Context, c PumpCoin) PumpCoin {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.rugcheck.xyz/v1/tokens/"+c.Mint+"/report", nil)
	if err != nil {
		return c
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return c
	}
	defer resp.Body.Close()
	var rep struct {
		MintAuthority   any     `json:"mintAuthority"`
		FreezeAuthority any     `json:"freezeAuthority"`
		Creator         string  `json:"creator"`
		TotalHolders    int     `json:"totalHolders"`
		CreatorBalance  float64 `json:"creatorBalance"`
		GraphInsiders   int     `json:"graphInsidersDetected"`
		TopHolders      []struct {
			Pct   float64 `json:"pct"`
			Owner string  `json:"owner"`
		} `json:"topHolders"`
	}
	if json.NewDecoder(resp.Body).Decode(&rep) != nil {
		return c
	}
	c.MintAuth = rep.MintAuthority != nil
	c.FreezeAuth = rep.FreezeAuthority != nil
	c.Holders = rep.TotalHolders
	c.Bundled = rep.GraphInsiders >= 8
	top := 0.0
	dev := 0.0
	for i, h := range rep.TopHolders {
		if i < 10 {
			top += h.Pct
		}
		if rep.Creator != "" && h.Owner == rep.Creator {
			dev = h.Pct
		}
	}
	c.Top10Pct = top
	c.DevPct = dev
	if rep.Creator != "" && dev == 0 && len(rep.TopHolders) > 0 {
		c.DevSold = true
	}
	return c
}

func (e *Engine) pumpSettings() PumpSettings {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return normalizePumpSettings(e.pumpCfg)
}

func (e *Engine) refreshPumpRadar(profile string) []RadarRow {
	cfg := e.pumpSettings()
	real := false
	e.mu.RLock()
	real = e.realModeLocked()
	e.mu.RUnlock()
	if real && !cfg.RealEnabled {
		return nil
	}
	if !real && !cfg.SimEnabled {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	coins := discoverPumpCoins(ctx)
	rows := make([]RadarRow, 0, len(coins))
	for _, c := range coins {
		ok, why := pumpFilter(c, profile, float64(cfg.MinAgeMin))
		risk := riskScore(6, c.Liquidity, 0.8, c.AgeMin/60, c.Top10Pct, "", 1)
		if c.Stage == "curve" {
			risk += 12
		}
		pot := potentialScore(8, 1, 1.5, "breakout")
		ev := expectedValue(pot, risk, 1.2, 60, profile)
		rows = append(rows, RadarRow{
			Symbol: c.Symbol, Venue: "pump.fun", Mint: c.Mint, Pool: c.Pool, Decimals: 6, Category: c.Stage, RiskScore: risk, RiskLevel: riskLevelOf(risk),
			Opportunity: 60, Potential: pot, EV: ev, RankScore: ev, Picked: ok, Why: why, Liquidity: c.Liquidity, AgeHours: c.AgeMin / 60,
		})
		e.mu.Lock()
		e.dynTokens = appendToken(e.dynTokens, TokenConfig{Symbol: c.Symbol, Mint: c.Mint, Decimals: 6, Pool: c.Pool, Group: "memecoins", AssetClass: AssetClassSolana, Venue: "pump.fun"})
		e.mu.Unlock()
	}
	e.mu.RLock()
	watched := append([]TokenConfig(nil), e.watchedTokens...)
	meta := e.dexMeta
	e.mu.RUnlock()
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.Symbol] = true
	}
	for _, tok := range watched {
		if tok.Venue != "pump.fun" || seen[tok.Symbol] {
			continue
		}
		c := meta[tok.Symbol]
		stage := c.Stage
		if stage == "" {
			stage = "curve"
		}
		ok, why := pumpProfileAllows(profile, stage)
		rows = append(rows, RadarRow{Symbol: tok.Symbol, Venue: "pump.fun", Mint: tok.Mint, Pool: tok.Pool, Decimals: tok.Decimals, Category: stage, RiskLevel: "alto", Picked: ok, Why: why, Liquidity: c.LiquidityUSD})
		e.mu.Lock()
		e.dynTokens = appendToken(e.dynTokens, tok)
		e.mu.Unlock()
	}
	return rows
}

func appendToken(list []TokenConfig, tok TokenConfig) []TokenConfig {
	for _, t := range list {
		if t.Mint == tok.Mint || t.Symbol == tok.Symbol {
			return list
		}
	}
	return append(list, tok)
}
