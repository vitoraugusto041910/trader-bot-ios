package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// v3.5.0: radar de memecoins Solana via DEX Screener + filtro RugCheck.
const (
	DexScreenerBaseURL = "https://api.dexscreener.com"
	RugCheckBaseURL    = "https://api.rugcheck.xyz"
	dexScanTTL         = 3 * time.Minute
	rugCacheTTL        = 30 * time.Minute
	dexTopN            = 20
	dexBatchSize       = 30
	dexMinLiquidity    = 30000.0
	dexMinVolume24h    = 40000.0
	dexMinTxns1h       = 20
)

var dexSkipMints = map[string]bool{
	"So11111111111111111111111111111111111111112":  true, // wSOL
	"EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v": true, // USDC
	"Es9vMFrzaCERmJfrF4H2FYD4KCoNkY11McCe8BenwNYB": true, // USDT
	"USD1ttGY1N17NEEHLmELoaybftRBUSErhqYiQzvEmuB":  true,
	"mSoLzYCxHdYgdzU16g5QSh3i5K3z3KZK7ytfqcJm7So":  true,
	"7dHbWXmci3dT8UFYWYZweBLXgycu7Y3iL6trKn1Y7ARj": true, // stSOL
	"J1toso1uCk3RLmjorhTtrVwY9HJ7X8V9yYac6Y7kGCPn": true, // JitoSOL
	"bSo13r4TkiE4KumL71LsHTPpL2euBYLFx6h9HP3piy1":  true, // bSOL
}

type DexScreenerClient struct {
	BaseURL     string
	RugCheckURL string
	HTTPClient  *http.Client
	rugClient   *http.Client

	mu       sync.Mutex
	scanAt   time.Time
	scan     []DexCandidate
	rugCache map[string]rugCacheEntry
}

type rugCacheEntry struct {
	at     time.Time
	status RugAssessment
}

type RugAssessment struct {
	Level string `json:"level"` // safe, warn, danger, unknown
	Label string `json:"label"` // Seguro, Atenção, Risco, or empty
	Score int    `json:"score"`
}

type DexCandidate struct {
	Symbol       string  `json:"symbol"`
	Name         string  `json:"name"`
	Mint         string  `json:"mint"`
	PairAddress  string  `json:"pair_address"`
	PriceUSD     float64 `json:"price_usd"`
	LiquidityUSD float64 `json:"liquidity_usd"`
	Volume24hUSD float64 `json:"volume_24h_usd"`
	MarketCapUSD float64 `json:"market_cap_usd"`
	Buys1h       int     `json:"buys_1h"`
	Sells1h      int     `json:"sells_1h"`
	ChangeH1     float64 `json:"change_h1"`
	Score        float64 `json:"score"`
	RugStatus    string  `json:"rug_status"`
	RugLabel     string  `json:"rug_label"`
	DexURL       string  `json:"dex_url"`
	GmgnURL      string  `json:"gmgn_url"`
	Decimals     int     `json:"decimals"`
	Watched      bool    `json:"watched,omitempty"`
	Venue        string  `json:"venue,omitempty"`
	Stage        string  `json:"stage,omitempty"`
	CurvePct     float64 `json:"curve_pct,omitempty"`
}

type DexRadarStatus struct {
	Active     bool   `json:"active"`
	Count      int    `json:"count"`
	LastScanAt int64  `json:"last_scan_at"`
	LastError  string `json:"last_error,omitempty"`
}

func NewDexScreenerClient() *DexScreenerClient {
	return &DexScreenerClient{
		BaseURL:     DexScreenerBaseURL,
		RugCheckURL: RugCheckBaseURL,
		HTTPClient:  &http.Client{Timeout: 12 * time.Second},
		rugClient:   &http.Client{Timeout: 3 * time.Second},
		rugCache:    map[string]rugCacheEntry{},
	}
}

func (c *DexScreenerClient) http() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 12 * time.Second}
}

func (c *DexScreenerClient) rugHTTP() *http.Client {
	if c.rugClient != nil {
		return c.rugClient
	}
	return &http.Client{Timeout: 3 * time.Second}
}

func (c *DexScreenerClient) base() string {
	if strings.TrimSpace(c.BaseURL) == "" {
		return DexScreenerBaseURL
	}
	return strings.TrimRight(c.BaseURL, "/")
}

func (c *DexScreenerClient) rugBase() string {
	if strings.TrimSpace(c.RugCheckURL) == "" {
		return RugCheckBaseURL
	}
	return strings.TrimRight(c.RugCheckURL, "/")
}

func (c *DexScreenerClient) getJSON(ctx context.Context, client *http.Client, rawURL string, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "SolanaTraderDesktop/3.5")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

type dexBoostItem struct {
	ChainID      string `json:"chainId"`
	TokenAddress string `json:"tokenAddress"`
}

type dexPair struct {
	ChainID     string `json:"chainId"`
	PairAddress string `json:"pairAddress"`
	PriceUSD    string `json:"priceUsd"`
	BaseToken   struct {
		Address string `json:"address"`
		Name    string `json:"name"`
		Symbol  string `json:"symbol"`
	} `json:"baseToken"`
	Liquidity struct {
		USD float64 `json:"usd"`
	} `json:"liquidity"`
	Volume struct {
		H24 float64 `json:"h24"`
	} `json:"volume"`
	Txns struct {
		H1 struct {
			Buys  int `json:"buys"`
			Sells int `json:"sells"`
		} `json:"h1"`
	} `json:"txns"`
	PriceChange struct {
		H1 float64 `json:"h1"`
	} `json:"priceChange"`
	MarketCap     float64 `json:"marketCap"`
	FDV           float64 `json:"fdv"`
	PairCreatedAt int64   `json:"pairCreatedAt"`
	DexID         string  `json:"dexId"`
}

func skipDexMint(mint string) bool {
	mint = strings.TrimSpace(mint)
	if mint == "" || dexSkipMints[mint] {
		return true
	}
	for _, t := range AllTokens {
		if t.Mint == mint {
			return true
		}
	}
	return false
}

func sanitizeDexSymbol(sym, mint string) string {
	sym = strings.ToUpper(strings.TrimSpace(sym))
	sym = strings.TrimPrefix(sym, "$")
	var b strings.Builder
	for _, r := range sym {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" {
		if len(mint) >= 6 {
			out = strings.ToUpper(mint[:6])
		} else {
			out = "MEME"
		}
	}
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

func dexCompositeScore(c DexCandidate) float64 {
	vol := math.Log10(math.Max(c.Volume24hUSD, 1))
	liq := math.Log10(math.Max(c.LiquidityUSD, 1))
	mom := c.ChangeH1
	if mom > 40 {
		mom = 40
	}
	if mom < -40 {
		mom = -40
	}
	bp := 0.5
	tot := c.Buys1h + c.Sells1h
	if tot > 0 {
		bp = float64(c.Buys1h) / float64(tot)
	}
	return vol*12 + liq*8 + mom*0.4 + bp*20
}

func pairPassesQuality(p dexPair) bool {
	if p.ChainID != "solana" || p.PairAddress == "" {
		return false
	}
	px, err := parsePositive(p.PriceUSD)
	if err != nil || px <= 0 {
		return false
	}
	if p.Liquidity.USD < dexMinLiquidity || p.Volume.H24 < dexMinVolume24h {
		return false
	}
	if p.Txns.H1.Buys+p.Txns.H1.Sells < 12 {
		return false
	}
	if p.PairCreatedAt > 0 && time.Since(time.UnixMilli(p.PairCreatedAt)) < 15*time.Minute {
		return false
	}
	if p.Txns.H1.Sells > 0 && float64(p.Txns.H1.Buys)/float64(p.Txns.H1.Sells) < 0.7 {
		return false
	}
	return true
}

func parsePositive(s string) (float64, error) {
	var f float64
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%f", &f)
	return f, err
}

func candidateFromPair(p dexPair) DexCandidate {
	px, _ := parsePositive(p.PriceUSD)
	mcap := p.MarketCap
	if mcap <= 0 {
		mcap = p.FDV
	}
	mint := p.BaseToken.Address
	c := DexCandidate{
		Symbol:       sanitizeDexSymbol(p.BaseToken.Symbol, mint),
		Name:         p.BaseToken.Name,
		Mint:         mint,
		PairAddress:  p.PairAddress,
		PriceUSD:     px,
		LiquidityUSD: p.Liquidity.USD,
		Volume24hUSD: p.Volume.H24,
		MarketCapUSD: mcap,
		Buys1h:       p.Txns.H1.Buys,
		Sells1h:      p.Txns.H1.Sells,
		ChangeH1:     p.PriceChange.H1,
		DexURL:       "https://dexscreener.com/solana/" + p.PairAddress,
		GmgnURL:      "https://gmgn.ai/sol/token/" + mint,
		Decimals:     6,
	}
	c.Score = dexCompositeScore(c)
	return c
}

func bestSolanaPair(pairs []dexPair, mint string) (dexPair, bool) {
	best := dexPair{}
	found := false
	for _, p := range pairs {
		if p.ChainID != "solana" {
			continue
		}
		if mint != "" && p.BaseToken.Address != "" && !strings.EqualFold(p.BaseToken.Address, mint) {
			continue
		}
		if !found || p.Liquidity.USD > best.Liquidity.USD {
			best = p
			found = true
		}
	}
	return best, found
}

func (c *DexScreenerClient) fetchMintList(ctx context.Context) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, 40)
	add := func(items []dexBoostItem) {
		for _, it := range items {
			if it.ChainID != "solana" || skipDexMint(it.TokenAddress) || seen[it.TokenAddress] {
				continue
			}
			seen[it.TokenAddress] = true
			out = append(out, it.TokenAddress)
		}
	}
	var boosts []dexBoostItem
	boostErr := c.getJSON(ctx, c.http(), c.base()+"/token-boosts/top/v1", &boosts)
	if boostErr == nil {
		add(boosts)
	}
	var profiles []dexBoostItem
	profErr := c.getJSON(ctx, c.http(), c.base()+"/token-profiles/latest/v1", &profiles)
	if profErr == nil {
		add(profiles)
	}
	for _, q := range []string{"SOL", "pump"} {
		var searched struct {
			Pairs []dexPair `json:"pairs"`
		}
		if c.getJSON(ctx, c.http(), c.base()+"/latest/dex/search?q="+q, &searched) == nil {
			for _, p := range searched.Pairs {
				if p.ChainID == "solana" && p.BaseToken.Address != "" && !seen[p.BaseToken.Address] && !skipDexMint(p.BaseToken.Address) {
					seen[p.BaseToken.Address] = true
					out = append(out, p.BaseToken.Address)
				}
			}
		}
	}
	if len(out) == 0 {
		if boostErr != nil {
			return nil, boostErr
		}
		if profErr != nil {
			return nil, profErr
		}
	}
	return out, nil
}

func (c *DexScreenerClient) fetchPairs(ctx context.Context, mints []string) ([]dexPair, error) {
	all := make([]dexPair, 0, len(mints))
	for i := 0; i < len(mints); i += dexBatchSize {
		end := i + dexBatchSize
		if end > len(mints) {
			end = len(mints)
		}
		u := c.base() + "/latest/dex/tokens/" + strings.Join(mints[i:end], ",")
		var resp struct {
			Pairs []dexPair `json:"pairs"`
		}
		if err := c.getJSON(ctx, c.http(), u, &resp); err != nil {
			return all, err
		}
		all = append(all, resp.Pairs...)
	}
	return all, nil
}

func classifyRug(rugged bool, score int, levels []string) RugAssessment {
	danger := rugged || score >= 2000
	warn := false
	for _, lv := range levels {
		switch strings.ToLower(strings.TrimSpace(lv)) {
		case "danger", "critical":
			danger = true
		case "warn", "warning":
			warn = true
		}
	}
	if danger {
		return RugAssessment{Level: "danger", Label: "Risco", Score: score}
	}
	if warn {
		return RugAssessment{Level: "warn", Label: "Atenção", Score: score}
	}
	return RugAssessment{Level: "safe", Label: "Seguro", Score: score}
}

func (c *DexScreenerClient) RugSummary(ctx context.Context, mint string) RugAssessment {
	c.mu.Lock()
	if c.rugCache == nil {
		c.rugCache = map[string]rugCacheEntry{}
	}
	if ent, ok := c.rugCache[mint]; ok && time.Since(ent.at) < rugCacheTTL {
		c.mu.Unlock()
		return ent.status
	}
	c.mu.Unlock()

	unknown := RugAssessment{Level: "unknown"}
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var raw struct {
		Rugged bool `json:"rugged"`
		Score  int  `json:"score"`
		Risks  []struct {
			Level string `json:"level"`
		} `json:"risks"`
	}
	err := c.getJSON(rctx, c.rugHTTP(), c.rugBase()+"/v1/tokens/"+url.PathEscape(mint)+"/report/summary", &raw)
	status := unknown
	if err == nil {
		levels := make([]string, 0, len(raw.Risks))
		for _, r := range raw.Risks {
			levels = append(levels, r.Level)
		}
		status = classifyRug(raw.Rugged, raw.Score, levels)
	}
	c.mu.Lock()
	c.rugCache[mint] = rugCacheEntry{at: time.Now(), status: status}
	c.mu.Unlock()
	return status
}

// ScanTop returns the cached top Solana memecoins, refreshing at most every 3 minutes.
func (c *DexScreenerClient) ScanTop(ctx context.Context, force bool) ([]DexCandidate, error) {
	c.mu.Lock()
	if !force && len(c.scan) > 0 && time.Since(c.scanAt) < dexScanTTL {
		out := append([]DexCandidate(nil), c.scan...)
		c.mu.Unlock()
		return out, nil
	}
	c.mu.Unlock()

	mints, err := c.fetchMintList(ctx)
	if err != nil {
		return nil, err
	}
	if len(mints) > 60 {
		mints = mints[:60]
	}
	pairs, err := c.fetchPairs(ctx, mints)
	if err != nil && len(pairs) == 0 {
		return nil, err
	}
	byMint := map[string]dexPair{}
	for _, mint := range mints {
		best, ok := bestSolanaPair(pairs, mint)
		if !ok || !pairPassesQuality(best) {
			continue
		}
		byMint[mint] = best
	}
	cands := make([]DexCandidate, 0, len(byMint))
	var rugMu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, p := range byMint {
		cand := candidateFromPair(p)
		wg.Add(1)
		sem <- struct{}{}
		go func(cand DexCandidate) {
			defer wg.Done()
			defer func() { <-sem }()
			rug := c.RugSummary(ctx, cand.Mint)
			cand.RugStatus = rug.Level
			cand.RugLabel = rug.Label
			if rug.Level == "danger" {
				return
			}
			rugMu.Lock()
			cands = append(cands, cand)
			rugMu.Unlock()
		}(cand)
	}
	wg.Wait()
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].Score == cands[j].Score {
			return cands[i].Volume24hUSD > cands[j].Volume24hUSD
		}
		return cands[i].Score > cands[j].Score
	})
	if len(cands) > dexTopN {
		cands = cands[:dexTopN]
	}
	c.mu.Lock()
	c.scan = append([]DexCandidate(nil), cands...)
	c.scanAt = time.Now()
	c.mu.Unlock()
	return cands, nil
}

func (c *DexScreenerClient) Search(ctx context.Context, query string) ([]DexCandidate, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("informe um nome ou contrato")
	}
	u := c.base() + "/latest/dex/search?q=" + url.QueryEscape(query)
	var resp struct {
		Pairs []dexPair `json:"pairs"`
	}
	if err := c.getJSON(ctx, c.http(), u, &resp); err != nil {
		return nil, err
	}
	best := map[string]dexPair{}
	for _, p := range resp.Pairs {
		if p.ChainID != "solana" || dexSkipMints[p.BaseToken.Address] || p.BaseToken.Address == "" {
			continue
		}
		prev, ok := best[p.BaseToken.Address]
		if !ok || p.Liquidity.USD > prev.Liquidity.USD {
			best[p.BaseToken.Address] = p
		}
	}
	out := make([]DexCandidate, 0, len(best))
	for _, p := range best {
		if p.PairAddress == "" {
			continue
		}
		px, _ := parsePositive(p.PriceUSD)
		if px <= 0 {
			continue
		}
		cand := candidateFromPair(p)
		rug := c.RugSummary(ctx, cand.Mint)
		cand.RugStatus = rug.Level
		cand.RugLabel = rug.Label
		out = append(out, cand)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LiquidityUSD > out[j].LiquidityUSD })
	if len(out) > 8 {
		out = out[:8]
	}
	return out, nil
}

func (c *DexScreenerClient) LookupMint(ctx context.Context, mint string) (DexCandidate, error) {
	mint = strings.TrimSpace(mint)
	if mint == "" || skipDexMint(mint) {
		return DexCandidate{}, fmt.Errorf("contrato Solana inválido")
	}
	pairs, err := c.fetchPairs(ctx, []string{mint})
	if err != nil {
		return DexCandidate{}, err
	}
	best, ok := bestSolanaPair(pairs, mint)
	if !ok {
		return DexCandidate{}, fmt.Errorf("nenhum pool Solana encontrado para esse contrato")
	}
	cand := candidateFromPair(best)
	rug := c.RugSummary(ctx, cand.Mint)
	cand.RugStatus = rug.Level
	cand.RugLabel = rug.Label
	return cand, nil
}

// buyPressureAdjust nudges a chart score by at most 3 points.
func buyPressureAdjust(score, buys, sells int) int {
	tot := buys + sells
	if tot < 8 {
		return score
	}
	ratio := float64(buys) / float64(tot)
	delta := 0
	switch {
	case ratio >= 0.62:
		delta = 3
	case ratio >= 0.55:
		delta = 1
	case ratio <= 0.38:
		delta = -3
	case ratio <= 0.45:
		delta = -1
	}
	score += delta
	if score < 0 {
		return 0
	}
	if score > 100 {
		return 100
	}
	return score
}

func looksLikeMint(q string) bool {
	q = strings.TrimSpace(q)
	if len(q) < 32 || len(q) > 48 {
		return false
	}
	for _, r := range q {
		if (r >= '1' && r <= '9') || (r >= 'A' && r <= 'H') || (r >= 'J' && r <= 'N') || (r >= 'P' && r <= 'Z') || (r >= 'a' && r <= 'k') || (r >= 'm' && r <= 'z') {
			continue
		}
		return false
	}
	return true
}
