package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

const universeRefreshTTL = 12 * time.Minute

type RadarRow struct {
	Symbol      string  `json:"symbol"`
	Venue       string  `json:"venue"`
	RiskLevel   string  `json:"risk_level"`
	RiskScore   float64 `json:"risk_score"`
	Opportunity float64 `json:"opportunity"`
	RankScore   float64 `json:"rank_score"`
	Picked      bool    `json:"picked"`
	Why         string  `json:"why"`
	Liquidity   float64 `json:"liquidity_usd,omitempty"`
	AgeHours    float64 `json:"age_hours,omitempty"`
}

type capitalSpec struct {
	Epic, Symbol, Kind string
}

var capitalWatchlist = []capitalSpec{
	{"GOLD", "XAUUSD", "gold"},
	{"SILVER", "XAGUSD", "commodity"},
	{"OIL_CRUDE", "OIL", "commodity"},
	{"EURUSD", "EURUSD", "fx"},
	{"GBPUSD", "GBPUSD", "fx"},
	{"USDJPY", "USDJPY", "fx"},
	{"US100", "US100", "index"},
	{"US500", "US500", "index"},
	{"DE40", "DE40", "index"},
	{"BTCUSD", "BTCUSD", "crypto"},
	{"ETHUSD", "ETHUSD", "crypto"},
	{"SOLUSD", "SOLUSD", "crypto"},
}

func capitalToken(spec capitalSpec) TokenConfig {
	return TokenConfig{Symbol: spec.Symbol, Mint: spec.Symbol, Decimals: 2, Pool: spec.Epic, Group: "forex", AssetClass: AssetClassForex, Epic: spec.Epic, Venue: "capital"}
}

func profileScanN(profile string) int {
	switch normalizeProfile(profile) {
	case ProfileConservative:
		return 12
	case ProfileAggressive:
		return 30
	default:
		return 20
	}
}

func riskLevelOf(score float64) string {
	if score < 35 {
		return "baixo"
	}
	if score < 65 {
		return "médio"
	}
	return "alto"
}

func venueOf(pos Position, route string) string {
	if pos.Venue != "" {
		return pos.Venue
	}
	if strings.Contains(strings.ToLower(route), "phantom") {
		return "phantom"
	}
	if pos.IsForex() || strings.Contains(strings.ToLower(route), "capital") {
		return "capital"
	}
	return "dex"
}

func (p Position) ReasonRisk() string {
	if p.RiskLevel != "" {
		return p.RiskLevel
	}
	return ""
}

// riskScore 0..100. Higher means riskier.
func riskScore(atrPct, liquidity, spreadPct, ageHours, holderPct float64, rug string, leverage float64) float64 {
	score := 0.0
	score += math.Min(30, math.Max(0, atrPct)*4)
	if liquidity <= 0 {
		score += 18
	} else if liquidity < 100_000 {
		score += 22
	} else if liquidity < 500_000 {
		score += 14
	} else if liquidity < 5_000_000 {
		score += 7
	}
	score += math.Min(15, math.Max(0, spreadPct)*20)
	if ageHours > 0 && ageHours < 24 {
		score += 20
	} else if ageHours > 0 && ageHours < 24*7 {
		score += 12
	} else if ageHours > 0 && ageHours < 24*90 {
		score += 5
	}
	if holderPct >= 40 {
		score += 16
	} else if holderPct >= 20 {
		score += 8
	}
	switch strings.ToLower(rug) {
	case "danger":
		score += 30
	case "warn":
		score += 10
	}
	if leverage > 20 {
		score += 8
	} else if leverage > 5 {
		score += 4
	}
	if score > 100 {
		score = 100
	}
	return math.Round(score*10) / 10
}

func profileAllows(profile, venue, kind string, liquidity, ageHours float64, core bool) (bool, string) {
	profile = normalizeProfile(profile)
	if venue == "capital" {
		switch profile {
		case ProfileConservative:
			if kind == "crypto" {
				return false, "Conservador não opera CFD de cripto"
			}
			return true, "Capital.com líquido para o perfil"
		case ProfileMedium:
			return true, "Capital.com liberado no Moderado"
		default:
			return true, "Capital.com liberado no Agressivo"
		}
	}
	if core && profile == ProfileConservative {
		if kind == "majors" || kind == "both" {
			return true, "núcleo líquido do Conservador"
		}
		return false, "Conservador evita memecoin do núcleo"
	}
	minLiq, minAge := 100_000.0, 24.0
	switch profile {
	case ProfileConservative:
		minLiq, minAge = 5_000_000, 24*90
	case ProfileMedium:
		minLiq, minAge = 500_000, 24*7
	}
	if liquidity > 0 && liquidity < minLiq {
		return false, fmt.Sprintf("liquidez $%.0f abaixo do mínimo do perfil", liquidity)
	}
	if ageHours > 0 && ageHours < minAge {
		return false, fmt.Sprintf("idade %.0fh abaixo do mínimo do perfil", ageHours)
	}
	if profile == ProfileConservative && !core {
		return false, "Conservador não entra em memecoin nova"
	}
	return true, "passou no filtro do perfil"
}

func rankScore(opportunity, risk float64, profile string) float64 {
	penalty := 0.55
	switch normalizeProfile(profile) {
	case ProfileConservative:
		penalty = 0.85
	case ProfileAggressive:
		penalty = 0.25
	}
	return opportunity - risk*penalty
}

func sizeForRisk(base, risk float64) float64 {
	scale := 1 - math.Min(0.7, risk/140)
	size := base * scale
	if size < MinOrderUSD {
		size = MinOrderUSD
	}
	return size
}

func brazilLeverageCap(kind string, accountLev, profileLev float64) float64 {
	cap := 20.0
	switch kind {
	case "gold", "commodity":
		cap = 200
	case "fx":
		cap = 30
	case "index":
		cap = 20
	case "crypto":
		cap = 20
	}
	lev := profileLev
	if lev <= 0 {
		lev = 1
	}
	if accountLev > 0 && accountLev < lev {
		lev = accountLev
	}
	if lev > cap {
		lev = cap
	}
	if lev < 1 {
		lev = 1
	}
	return lev
}

func capitalKind(symbol string) string {
	for _, spec := range capitalWatchlist {
		if spec.Symbol == symbol || spec.Epic == symbol {
			return spec.Kind
		}
	}
	if symbol == "XAUUSD" {
		return "gold"
	}
	return "fx"
}

func (e *Engine) refreshUniverse(force bool) {
	e.mu.RLock()
	fresh := !force && !e.universeAt.IsZero() && time.Since(e.universeAt) < universeRefreshTTL
	profile := e.profile
	client := e.capitalClientSnapshotLocked()
	capitalOK := e.capitalConfiguredLocked()
	e.mu.RUnlock()
	if fresh {
		return
	}
	rows := e.buildRadar(profile, capitalOK, client)
	e.mu.Lock()
	e.radar = rows
	e.universeAt = time.Now()
	e.mu.Unlock()
}

func (e *Engine) buildRadar(profile string, capitalOK bool, client *CapitalClient) []RadarRow {
	rows := make([]RadarRow, 0, 40)
	for _, tok := range AllTokens {
		venue, kind := "dex", tok.Group
		liq, age := 8_000_000.0, 24*400.0
		if tok.IsForex() {
			venue, kind, liq = "capital", "gold", 50_000_000
		} else if tok.Group == "majors" || tok.Group == "both" {
			liq = 20_000_000
		}
		ok, why := profileAllows(profile, venue, kind, liq, age, true)
		risk := riskScore(1.2, liq, 0.05, age, 8, "safe", 1)
		if tok.IsForex() {
			risk = riskScore(0.4, liq, 0.02, age, 0, "", 5)
		}
		rows = append(rows, RadarRow{Symbol: tok.Symbol, Venue: venue, RiskScore: risk, RiskLevel: riskLevelOf(risk), Opportunity: 50, RankScore: rankScore(50, risk, profile), Picked: ok, Why: why, Liquidity: liq, AgeHours: age})
	}
	if e.dex != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		cands, _ := e.dex.ScanTop(ctx, false)
		cancel()
		for _, c := range cands {
			age := 48.0
			ok, why := profileAllows(profile, "dex", "memecoins", c.LiquidityUSD, age, false)
			if c.RugStatus == "danger" {
				ok, why = false, "RugCheck marcou risco"
			}
			risk := riskScore(3, c.LiquidityUSD, 0.2, age, 15, c.RugStatus, 1)
			rows = append(rows, RadarRow{Symbol: c.Symbol, Venue: "dex", RiskScore: risk, RiskLevel: riskLevelOf(risk), Opportunity: c.Score, RankScore: rankScore(c.Score, risk, profile), Picked: ok, Why: why, Liquidity: c.LiquidityUSD, AgeHours: age})
		}
		e.mergeGeckoTrending(&rows, profile)
	}
	if capitalOK && client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		for _, spec := range capitalWatchlist {
			mkt, err := client.Market(ctx, spec.Epic)
			ok, why := profileAllows(profile, "capital", spec.Kind, 20_000_000, 24*400, true)
			if err != nil {
				ok, why = false, "Capital.com sem cotação: "+err.Error()
			} else if mkt.MarketStatus != "" && !strings.EqualFold(mkt.MarketStatus, "TRADEABLE") {
				ok, why = false, "mercado "+mkt.MarketStatus
			}
			spread := 0.0
			if mkt.Bid > 0 && mkt.Offer > 0 {
				spread = (mkt.Offer - mkt.Bid) / ((mkt.Offer + mkt.Bid) / 2) * 100
			}
			risk := riskScore(0.5, 20_000_000, spread, 24*400, 0, "", mkt.Leverage)
			rows = append(rows, RadarRow{Symbol: spec.Symbol, Venue: "capital", RiskScore: risk, RiskLevel: riskLevelOf(risk), Opportunity: 55, RankScore: rankScore(55, risk, profile), Picked: ok, Why: why, Liquidity: 20_000_000})
			e.ensureCapitalPair(spec, mkt)
		}
		cancel()
		e.rememberCapitalSession(client)
	}
	e.addPhantomHoldings(&rows, profile)
	sort.Slice(rows, func(i, j int) bool { return rows[i].RankScore > rows[j].RankScore })
	limit := profileScanN(profile)
	picked := 0
	for i := range rows {
		if !rows[i].Picked {
			continue
		}
		picked++
		if picked > limit {
			rows[i].Picked = false
			rows[i].Why = "fora do top do perfil"
		}
	}
	return rows
}

func (e *Engine) mergeGeckoTrending(rows *[]RadarRow, profile string) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.geckoterminal.com/api/v2/networks/solana/trending_pools?page=1", nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var payload struct {
		Data []struct {
			Attributes struct {
				Name        string `json:"name"`
				Address     string `json:"address"`
				ReserveUSD  string `json:"reserve_in_usd"`
				PoolCreated string `json:"pool_created_at"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&payload) != nil {
		return
	}
	seen := map[string]bool{}
	for _, row := range *rows {
		seen[row.Symbol] = true
	}
	for _, item := range payload.Data {
		sym := strings.ToUpper(strings.Split(item.Attributes.Name, " ")[0])
		sym = strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, sym)
		if sym == "" || seen[sym] {
			continue
		}
		liq := 0.0
		fmt.Sscanf(item.Attributes.ReserveUSD, "%f", &liq)
		age := 72.0
		ok, why := profileAllows(profile, "dex", "memecoins", liq, age, false)
		risk := riskScore(4, liq, 0.25, age, 18, "unknown", 1)
		*rows = append(*rows, RadarRow{Symbol: sym, Venue: "dex", RiskScore: risk, RiskLevel: riskLevelOf(risk), Opportunity: 40, RankScore: rankScore(40, risk, profile), Picked: ok, Why: "GeckoTerminal · " + why, Liquidity: liq, AgeHours: age})
		seen[sym] = true
	}
}

func (e *Engine) ensureCapitalPair(spec capitalSpec, mkt CapitalMarket) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pairs[spec.Symbol] == nil {
		e.pairs[spec.Symbol] = &PairSnapshot{Symbol: spec.Symbol, Mint: spec.Symbol, Group: "forex", AssetClass: AssetClassForex, Pool: spec.Epic}
	}
	if mkt.Bid > 0 && mkt.Offer > 0 {
		e.pairs[spec.Symbol].Price = (mkt.Bid + mkt.Offer) / 2
	}
}

func (e *Engine) addPhantomHoldings(rows *[]RadarRow, profile string) {
	if !phantomWallet.ready() {
		return
	}
	mints := phantomWallet.heldMints()
	for _, mint := range mints {
		sym := mint
		if len(sym) > 6 {
			sym = strings.ToUpper(sym[:6])
		}
		*rows = append(*rows, RadarRow{Symbol: sym, Venue: "phantom", RiskScore: 20, RiskLevel: "baixo", Opportunity: 45, RankScore: rankScore(45, 20, profile), Picked: true, Why: "saldo já está na Phantom · acompanhado para saída"})
	}
}

func (m *MarketClient) capitalMid(epic string) float64 {
	client, _ := m.capitalFeed()
	if client == nil || epic == "" {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	mkt, err := client.Market(ctx, epic)
	if err != nil || mkt.Bid <= 0 || mkt.Offer <= 0 {
		return 0
	}
	return (mkt.Bid + mkt.Offer) / 2
}

func (m *MarketClient) capitalSpread(epic string) (float64, bool) {
	client, _ := m.capitalFeed()
	if client == nil || epic == "" {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	mkt, err := client.Market(ctx, epic)
	if err != nil || mkt.Bid <= 0 || mkt.Offer <= 0 {
		return 0, false
	}
	mid := (mkt.Bid + mkt.Offer) / 2
	return (mkt.Offer - mkt.Bid) / mid * 100, true
}

func (e *Engine) fetchCapitalChart(tok TokenConfig) chartFetchResult {
	res := chartFetchResult{}
	client, _ := e.market.capitalFeed()
	if client == nil {
		return res
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	c1h, err1 := client.Candles(ctx, tok.Epic, "1h", 72)
	c15, err2 := client.Candles(ctx, tok.Epic, "15m", 72)
	c5, _ := client.Candles(ctx, tok.Epic, "5m", 72)
	if err1 != nil || err2 != nil || len(c1h) < 16 || len(c15) < 16 {
		return res
	}
	res.c1h, res.c15m, res.c5m, res.haveData = c1h, c15, c5, true
	if sp, ok := e.market.capitalSpread(tok.Epic); ok {
		res.spreadPct, res.spreadOK = sp, true
	}
	return res
}

func (e *Engine) radarRiskLocked(sym string) float64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, row := range e.radar {
		if row.Symbol == sym {
			return row.RiskScore
		}
	}
	return 0
}

func (e *Engine) mirrorCapitalCloseEpic(epic string) {
	if epic == "" || epic == "GOLD" {
		e.mirrorCapitalClose()
		return
	}
	e.mu.RLock()
	live := e.capitalExecutesLocked()
	client := e.capitalClientSnapshotLocked()
	e.mu.RUnlock()
	if !live || client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = client.CloseEpic(ctx, epic)
	}()
}

func (p *phantomRuntime) heldMints() []string {
	cfg := p.status()
	if cfg.PublicKey == "" {
		return nil
	}
	raw, err := p.rpc("getTokenAccountsByOwner", []any{
		cfg.PublicKey,
		map[string]any{"programId": "TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA"},
		map[string]any{"encoding": "jsonParsed"},
	})
	if err != nil {
		return nil
	}
	var parsed struct {
		Value []struct {
			Account struct {
				Data struct {
					Parsed struct {
						Info struct {
							Mint string `json:"mint"`
						} `json:"info"`
					} `json:"parsed"`
				} `json:"data"`
			} `json:"account"`
		} `json:"value"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return nil
	}
	out := make([]string, 0, len(parsed.Value))
	for _, row := range parsed.Value {
		if row.Account.Data.Parsed.Info.Mint != "" {
			out = append(out, row.Account.Data.Parsed.Info.Mint)
		}
	}
	return out
}

func venueForToken(tok TokenConfig, real bool) string {
	if tok.IsForex() || tok.Epic != "" {
		return "capital"
	}
	if real {
		return "phantom"
	}
	return "dex"
}

func mergeCapitalBook(prev, capital []Position) []Position {
	out := append([]Position(nil), capital...)
	for _, pos := range prev {
		if pos.Venue == "phantom" || strings.HasPrefix(pos.Route, "Phantom") {
			out = append(out, pos)
		}
	}
	return out
}

func (e *Engine) radarTokensLocked() []TokenConfig {
	if e.universe != "auto" {
		return e.universeTokensLocked()
	}
	seen := map[string]bool{}
	out := make([]TokenConfig, 0, len(e.radar))
	add := func(t TokenConfig) {
		if t.Symbol == "" || seen[t.Symbol] {
			return
		}
		seen[t.Symbol] = true
		out = append(out, t)
	}
	for _, row := range e.radar {
		if !row.Picked {
			continue
		}
		if tok, ok := e.lookupTokenLocked(row.Symbol); ok {
			add(tok)
			continue
		}
		for _, spec := range capitalWatchlist {
			if spec.Symbol == row.Symbol {
				add(capitalToken(spec))
			}
		}
	}
	for _, tok := range AllTokens {
		add(tok)
	}
	for _, pos := range e.positions {
		if tok, ok := e.lookupTokenLocked(pos.Symbol); ok {
			add(tok)
		}
	}
	return out
}
