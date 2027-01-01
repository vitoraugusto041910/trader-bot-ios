package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type candleCacheEntry struct {
	fetchedAt time.Time
	candles   []Candle
}

type spreadCacheEntry struct {
	fetchedAt time.Time
	spreadPct float64
}

type MarketClient struct {
	httpClient     *http.Client
	jupBase        string
	geckoBase      string
	dexBase        string
	okxBase        string
	krakenBase     string
	swissquoteBase string
	geckoMu        sync.Mutex
	lastGeckoReq   time.Time
	cacheMu        sync.RWMutex
	candleCache    map[string]candleCacheEntry
	spreadCache    map[string]spreadCacheEntry
	priceMu        sync.Mutex
	priceAt        time.Time
	priceCache     map[string]float64
	livePriceAt    map[string]time.Time

	capitalMu      sync.Mutex
	capitalClient  *CapitalClient
	capitalEpic    string
	capitalQuote   ForexQuote
	capitalQuoteAt time.Time
	capitalCandles map[string]candleCacheEntry
}

func NewMarketClient() *MarketClient {
	return &MarketClient{
		httpClient: &http.Client{
			Timeout: 12 * time.Second,
		},
		jupBase:        "https://lite-api.jup.ag",
		geckoBase:      "https://api.geckoterminal.com/api/v2",
		dexBase:        "https://api.dexscreener.com",
		okxBase:        "https://www.okx.com",
		krakenBase:     "https://api.kraken.com",
		swissquoteBase: "https://forex-data-feed.swissquote.com",
		candleCache:    make(map[string]candleCacheEntry),
		spreadCache:    make(map[string]spreadCacheEntry),
		capitalCandles: make(map[string]candleCacheEntry),
	}
}

func (m *MarketClient) SetCapitalFeed(client *CapitalClient, epic string) {
	if m == nil {
		return
	}
	m.capitalMu.Lock()
	m.capitalClient = client
	m.capitalEpic = strings.ToUpper(strings.TrimSpace(epic))
	if m.capitalEpic == "" {
		m.capitalEpic = CapitalDefaultEpic
	}
	m.capitalQuoteAt = time.Time{}
	m.capitalCandles = make(map[string]candleCacheEntry)
	m.capitalMu.Unlock()
}

func (m *MarketClient) capitalFeed() (*CapitalClient, string) {
	if m == nil {
		return nil, ""
	}
	m.capitalMu.Lock()
	defer m.capitalMu.Unlock()
	return m.capitalClient, m.capitalEpic
}

func (m *MarketClient) getJSON(rawURL string, gecko bool, out any) error {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if gecko {
			m.geckoMu.Lock()
			elapsed := time.Since(m.lastGeckoReq)
			minGap := 1600 * time.Millisecond
			if elapsed < minGap {
				time.Sleep(minGap - elapsed)
			}
			m.lastGeckoReq = time.Now()
			m.geckoMu.Unlock()
		}

		req, err := http.NewRequest("GET", rawURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "SolanaTraderDesktop/3.1")
		req.Header.Set("Accept", "application/json")

		resp, err := m.httpClient.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * 700 * time.Millisecond)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if attempt >= 1 {
				break
			}
			time.Sleep(700 * time.Millisecond)
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("json decode: %w", err)
		}
		return nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("request failed")
	}
	return lastErr
}

// GetPrices fetches USD prices via Jupiter Price v3 with DexScreener fallback.
func (m *MarketClient) GetPrices(tokens []TokenConfig) (map[string]float64, error) {
	m.priceMu.Lock()
	if m.priceCache != nil && time.Since(m.priceAt) < 6*time.Second {
		out := make(map[string]float64, len(tokens))
		missing := false
		for _, t := range tokens {
			if px := m.priceCache[t.Symbol]; px > 0 {
				out[t.Symbol] = px
			} else {
				missing = true
				break
			}
		}
		if !missing && len(out) > 0 {
			m.priceMu.Unlock()
			return out, nil
		}
	}
	m.priceMu.Unlock()

	prices, err := m.fetchPrices(tokens)
	m.priceMu.Lock()
	if m.livePriceAt != nil {
		for _, t := range tokens {
			if px := m.priceCacheLiveLocked(t.Symbol); px > 0 { prices[t.Symbol] = px }
		}
	}
	m.priceMu.Unlock()
	if err != nil && len(prices) > 0 { err = nil }
	if err == nil && len(prices) > 0 {
		m.priceMu.Lock()
		if m.priceCache == nil {
			m.priceCache = map[string]float64{}
		}
		for sym, px := range prices {
			m.priceCache[sym] = px
		}
		m.priceAt = time.Now()
		m.priceMu.Unlock()
	}
	return prices, err
}

func (m *MarketClient) SetLivePrice(symbol string, price float64) {
	if m == nil || strings.TrimSpace(symbol) == "" || price <= 0 { return }
	m.priceMu.Lock()
	if m.priceCache == nil { m.priceCache = map[string]float64{} }
	if m.livePriceAt == nil { m.livePriceAt = map[string]time.Time{} }
	m.priceCache[symbol] = price
	m.livePriceAt[symbol] = time.Now()
	m.priceMu.Unlock()
}

func (m *MarketClient) priceCacheLiveLocked(symbol string) float64 {
	if time.Since(m.livePriceAt[symbol]) > 5*time.Second { return 0 }
	return m.priceCache[symbol]
}

func (m *MarketClient) fetchPrices(tokens []TokenConfig) (map[string]float64, error) {
	prices := make(map[string]float64, len(tokens))
	mints := make([]string, 0, len(tokens))
	solTokens := make([]TokenConfig, 0, len(tokens))
	hasForex := false
	for _, t := range tokens {
		if t.IsForex() {
			hasForex = true
			continue
		}
		mints = append(mints, t.Mint)
		solTokens = append(solTokens, t)
	}

	var err error
	if len(mints) > 0 {
		u := fmt.Sprintf("%s/price/v3?ids=%s", m.jupBase, url.QueryEscape(strings.Join(mints, ",")))
		var jupResp map[string]struct {
			USDPrice float64 `json:"usdPrice"`
		}
		err = m.getJSON(u, false, &jupResp)
		if err == nil {
			for _, t := range solTokens {
				if v, ok := jupResp[t.Mint]; ok && v.USDPrice > 0 {
					prices[t.Symbol] = v.USDPrice
				}
			}
		}

		for _, t := range solTokens {
			if prices[t.Symbol] > 0 {
				continue
			}
			if px, dexErr := m.getDexScreenerPrice(t.Mint); dexErr == nil && px > 0 {
				prices[t.Symbol] = px
			}
		}
	}

	if hasForex {
		if q, fxErr := m.GetXAUQuote(); fxErr == nil && q.Mid > 0 {
			prices["XAUUSD"] = q.Mid
		} else if len(prices) == 0 && err == nil {
			err = fxErr
		}
		for _, t := range tokens {
			if !t.IsForex() || t.Symbol == "XAUUSD" {
				continue
			}
			if px := m.capitalMid(t.Epic); px > 0 {
				prices[t.Symbol] = px
			}
		}
	}

	if len(prices) == 0 {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("nenhum preço retornado")
	}
	return prices, nil
}

func (m *MarketClient) getDexScreenerPrice(mint string) (float64, error) {
	u := fmt.Sprintf("%s/latest/dex/tokens/%s", m.dexBase, url.PathEscape(mint))
	var resp struct {
		Pairs []struct {
			ChainID   string `json:"chainId"`
			PriceUSD  string `json:"priceUsd"`
			Liquidity struct {
				USD float64 `json:"usd"`
			} `json:"liquidity"`
		} `json:"pairs"`
	}
	if err := m.getJSON(u, false, &resp); err != nil {
		return 0, err
	}
	bestLiq := -1.0
	bestPx := 0.0
	for _, p := range resp.Pairs {
		if p.ChainID != "solana" {
			continue
		}
		px, err := strconv.ParseFloat(p.PriceUSD, 64)
		if err != nil || px <= 0 {
			continue
		}
		if p.Liquidity.USD > bestLiq {
			bestLiq = p.Liquidity.USD
			bestPx = px
		}
	}
	if bestPx <= 0 {
		return 0, fmt.Errorf("no dexscreener price")
	}
	return bestPx, nil
}

// GetRoundTripSpreadPct measures real Jupiter round-trip spread for $20 USDC (cached 5 min).
func (m *MarketClient) GetRoundTripSpreadPct(tok TokenConfig) (float64, error) {
	if tok.IsForex() {
		if tok.Epic != "" && tok.Epic != "GOLD" && tok.Symbol != "XAUUSD" {
			if sp, ok := m.capitalSpread(tok.Epic); ok {
				return sp, nil
			}
			return 0.03, nil
		}
		q, err := m.GetXAUQuote()
		if err != nil {
			return 0.02, nil
		}
		return q.SpreadPct, nil
	}
	m.cacheMu.RLock()
	if sc, ok := m.spreadCache[tok.Symbol]; ok && time.Since(sc.fetchedAt) < 5*time.Minute {
		m.cacheMu.RUnlock()
		return sc.spreadPct, nil
	}
	m.cacheMu.RUnlock()

	usdcIn := int64(math.Round(TradeSizeUSD * math.Pow10(USDCDecimals)))
	buyQ, err := m.fetchJupiterQuote(USDCMint, tok.Mint, usdcIn)
	if err != nil || buyQ.OutAmount <= 0 {
		return 0, fmt.Errorf("buy quote: %v", err)
	}
	sellQ, err := m.fetchJupiterQuote(tok.Mint, USDCMint, buyQ.OutAmount)
	if err != nil || sellQ.OutAmount <= 0 {
		return 0, fmt.Errorf("sell quote: %v", err)
	}
	usdcBack := float64(sellQ.OutAmount) / math.Pow10(USDCDecimals)
	spreadPct := math.Max(0, (1.0-usdcBack/TradeSizeUSD)*100.0)

	m.cacheMu.Lock()
	m.spreadCache[tok.Symbol] = spreadCacheEntry{fetchedAt: time.Now(), spreadPct: spreadPct}
	m.cacheMu.Unlock()
	return spreadPct, nil
}

// GetBuyQuote gets a realistic Jupiter Swap Quote v1 for buying token with usdSize USDC.
func (m *MarketClient) GetBuyQuote(tok TokenConfig, usdSize float64, fallbackSpot float64) QuoteResult {
	if tok.IsForex() {
		if tok.Epic != "" && tok.Symbol != "XAUUSD" {
			if px := m.capitalMid(tok.Epic); px > 0 {
				return QuoteResult{Price: px, Route: "Capital.com " + tok.Epic}
			}
		} else if q, err := m.GetXAUQuote(); err == nil && q.Ask > 0 {
			execPx := q.Ask * (1.0 + ForexSlipBps/10000.0)
			return QuoteResult{Price: round2(execPx), Route: q.Source + " (Ask)"}
		}
		execPx := fallbackSpot * (1.0 + 0.0002)
		return QuoteResult{Price: round2(execPx), Route: "Forex Spot + 2bps (fallback)", Fallback: true}
	}
	usdcIn := int64(math.Round(usdSize * math.Pow10(USDCDecimals)))
	q, err := m.fetchJupiterQuote(USDCMint, tok.Mint, usdcIn)
	if err == nil && q.OutAmount > 0 {
		qty := float64(q.OutAmount) / math.Pow10(tok.Decimals)
		rawPx := usdSize / qty
		execPx := rawPx * (1.0 + ExtraSlipBps/10000.0)
		q.Price = execPx
		return q
	}
	execPx := fallbackSpot * 1.0015
	return QuoteResult{
		InAmount:  usdcIn,
		OutAmount: int64(math.Round((usdSize / execPx) * math.Pow10(tok.Decimals))),
		Price:     execPx,
		Route:     "Spot + 15bps (fallback)",
		Fallback:  true,
	}
}

// GetSellQuote gets a realistic Jupiter Swap Quote v1 for selling token qty back to USDC.
func (m *MarketClient) GetSellQuote(tok TokenConfig, qty float64, fallbackSpot float64) QuoteResult {
	if tok.IsForex() {
		if tok.Epic != "" && tok.Symbol != "XAUUSD" {
			if px := m.capitalMid(tok.Epic); px > 0 {
				return QuoteResult{Price: px, Route: "Capital.com " + tok.Epic}
			}
		} else if q, err := m.GetXAUQuote(); err == nil && q.Bid > 0 {
			execPx := q.Bid * (1.0 - ForexSlipBps/10000.0)
			return QuoteResult{Price: round2(execPx), Route: q.Source + " (Bid)"}
		}
		execPx := fallbackSpot * (1.0 - 0.0002)
		return QuoteResult{Price: round2(execPx), Route: "Forex Spot - 2bps (fallback)", Fallback: true}
	}
	rawIn := int64(math.Round(qty * math.Pow10(tok.Decimals)))
	if rawIn <= 0 {
		rawIn = 1
	}
	q, err := m.fetchJupiterQuote(tok.Mint, USDCMint, rawIn)
	if err == nil && q.OutAmount > 0 {
		usdcOut := float64(q.OutAmount) / math.Pow10(USDCDecimals)
		rawPx := usdcOut / qty
		execPx := rawPx * (1.0 - ExtraSlipBps/10000.0)
		q.Price = execPx
		return q
	}
	execPx := fallbackSpot * 0.9985
	return QuoteResult{
		InAmount:  rawIn,
		OutAmount: int64(math.Round((qty * execPx) * math.Pow10(USDCDecimals))),
		Price:     execPx,
		Route:     "Spot - 15bps (fallback)",
		Fallback:  true,
	}
}

func (m *MarketClient) fetchJupiterQuote(inputMint, outputMint string, amount int64) (QuoteResult, error) {
	u := fmt.Sprintf("%s/swap/v1/quote?inputMint=%s&outputMint=%s&amount=%d&slippageBps=50&swapMode=ExactIn",
		m.jupBase, url.QueryEscape(inputMint), url.QueryEscape(outputMint), amount)
	var d struct {
		InAmount       string `json:"inAmount"`
		OutAmount      string `json:"outAmount"`
		PriceImpactPct string `json:"priceImpactPct"`
		RoutePlan      []struct {
			SwapInfo struct {
				Label string `json:"label"`
			} `json:"swapInfo"`
		} `json:"routePlan"`
	}
	if err := m.getJSON(u, false, &d); err != nil {
		return QuoteResult{}, err
	}
	inAmt, err1 := strconv.ParseInt(d.InAmount, 10, 64)
	outAmt, err2 := strconv.ParseInt(d.OutAmount, 10, 64)
	if err1 != nil || err2 != nil || outAmt <= 0 {
		return QuoteResult{}, fmt.Errorf("invalid quote amounts")
	}
	impact, _ := strconv.ParseFloat(d.PriceImpactPct, 64)
	labels := make([]string, 0, len(d.RoutePlan))
	for _, rp := range d.RoutePlan {
		lbl := strings.TrimSpace(rp.SwapInfo.Label)
		if lbl != "" {
			labels = append(labels, lbl)
		}
	}
	route := "Jupiter"
	if len(labels) > 0 {
		route = "Jupiter · " + strings.Join(labels, " > ")
	}
	return QuoteResult{
		InAmount:       inAmt,
		OutAmount:      outAmt,
		PriceImpactPct: impact * 100.0,
		Route:          route,
	}, nil
}

// GetCandles fetches OHLCV candles from GeckoTerminal (1m, 5m, 15m, 1h) with cache & resample fallback.
func (m *MarketClient) GetCandles(pool, tf string, limit int) ([]Candle, error) {
	if pool == "XAUT-USDT" || pool == "XAUUSD" {
		return m.GetXAUCandles(tf, limit)
	}
	cacheTTL := 45 * time.Second
	switch tf {
	case "1h":
		cacheTTL = 4 * time.Minute
	case "15m":
		cacheTTL = 90 * time.Second
	case "5m":
		cacheTTL = 45 * time.Second
	case "1m":
		cacheTTL = 25 * time.Second
	}
	key := fmt.Sprintf("%s:%s:%d", pool, tf, limit)
	m.cacheMu.RLock()
	if ce, ok := m.candleCache[key]; ok && time.Since(ce.fetchedAt) < cacheTTL && len(ce.candles) > 0 {
		out := make([]Candle, len(ce.candles))
		copy(out, ce.candles)
		m.cacheMu.RUnlock()
		return out, nil
	}
	m.cacheMu.RUnlock()

	unit := "minute"
	agg := 1
	stepSec := int64(60)
	switch tf {
	case "1m":
		unit, agg, stepSec = "minute", 1, 60
	case "5m":
		unit, agg, stepSec = "minute", 5, 300
	case "15m":
		unit, agg, stepSec = "minute", 15, 900
	case "1h":
		unit, agg, stepSec = "hour", 1, 3600
	default:
		unit, agg, stepSec = "minute", 15, 900
	}

	candles, err := m.fetchGeckoOHLCV(pool, unit, agg, limit)
	if err != nil {
		m.cacheMu.RLock()
		if ce, ok := m.candleCache[key]; ok && len(ce.candles) > 0 {
			out := make([]Candle, len(ce.candles))
			copy(out, ce.candles)
			m.cacheMu.RUnlock()
			return out, nil
		}
		m.cacheMu.RUnlock()
		return nil, err
	}

	if len(candles) == 0 && tf == "15m" {
		c5, err5 := m.fetchGeckoOHLCV(pool, "minute", 5, 600)
		if err5 == nil && len(c5) > 0 {
			candles = resampleCandles(c5, 900)
		}
	}
	if len(candles) == 0 && tf == "1h" {
		c15, err15 := m.fetchGeckoOHLCV(pool, "minute", 15, 300)
		if err15 == nil && len(c15) > 0 {
			candles = resampleCandles(c15, 3600)
		}
	}

	candles = normalizeAndFillCandles(candles, stepSec)
	if len(candles) > 0 {
		m.cacheMu.Lock()
		m.candleCache[key] = candleCacheEntry{fetchedAt: time.Now(), candles: candles}
		m.cacheMu.Unlock()
	}
	return candles, nil
}

func (m *MarketClient) fetchGeckoOHLCV(pool, unit string, aggregate, limit int) ([]Candle, error) {
	if limit > 1000 {
		limit = 1000
	}
	u := fmt.Sprintf("%s/networks/solana/pools/%s/ohlcv/%s?aggregate=%d&limit=%d&currency=usd&token=base",
		m.geckoBase, url.PathEscape(pool), unit, aggregate, limit)
	var resp struct {
		Data struct {
			Attributes struct {
				OHLCVList [][]float64 `json:"ohlcv_list"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := m.getJSON(u, true, &resp); err != nil {
		return nil, err
	}
	rows := resp.Data.Attributes.OHLCVList
	candles := make([]Candle, 0, len(rows))
	for _, r := range rows {
		if len(r) < 6 {
			continue
		}
		candles = append(candles, Candle{
			TS:     int64(r[0]),
			Open:   r[1],
			High:   r[2],
			Low:    r[3],
			Close:  r[4],
			Volume: r[5],
		})
	}
	return candles, nil
}

func normalizeAndFillCandles(in []Candle, stepSec int64) []Candle {
	if len(in) == 0 {
		return nil
	}
	dedup := make(map[int64]Candle, len(in))
	for _, c := range in {
		if c.Close > 0 {
			dedup[c.TS] = c
		}
	}
	keys := make([]int64, 0, len(dedup))
	for k := range dedup {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	if len(keys) == 0 {
		return nil
	}

	filled := make([]Candle, 0, len(keys)+16)
	filled = append(filled, dedup[keys[0]])
	for _, k := range keys[1:] {
		c := dedup[k]
		last := filled[len(filled)-1]
		t := last.TS + stepSec
		gaps := 0
		for t < c.TS && gaps < 120 {
			pc := filled[len(filled)-1].Close
			filled = append(filled, Candle{TS: t, Open: pc, High: pc, Low: pc, Close: pc, Volume: 0})
			t += stepSec
			gaps++
		}
		filled = append(filled, c)
	}
	return filled
}

func resampleCandles(in []Candle, targetSec int64) []Candle {
	if len(in) == 0 {
		return nil
	}
	sorted := make([]Candle, len(in))
	copy(sorted, in)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].TS < sorted[j].TS })

	var out []Candle
	for _, c := range sorted {
		bucket := (c.TS / targetSec) * targetSec
		if len(out) == 0 || out[len(out)-1].TS != bucket {
			out = append(out, Candle{
				TS:     bucket,
				Open:   c.Open,
				High:   c.High,
				Low:    c.Low,
				Close:  c.Close,
				Volume: c.Volume,
			})
		} else {
			cur := &out[len(out)-1]
			if c.High > cur.High {
				cur.High = c.High
			}
			if c.Low < cur.Low {
				cur.Low = c.Low
			}
			cur.Close = c.Close
			cur.Volume += c.Volume
		}
	}
	return out
}
