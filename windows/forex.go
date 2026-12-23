package main

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"
)

// ForexQuote holds a live bid/ask quote for XAUUSD.
type ForexQuote struct {
	Bid       float64
	Ask       float64
	Mid       float64
	SpreadPct float64
	Source    string
	FetchedAt time.Time
}

func (m *MarketClient) capitalXAUQuote() (ForexQuote, bool) {
	client, epic := m.capitalFeed()
	if client == nil || client.APIKey == "" {
		return ForexQuote{}, false
	}
	m.capitalMu.Lock()
	if m.capitalQuote.Mid > 0 && time.Since(m.capitalQuoteAt) < capitalQuoteTTL {
		q := m.capitalQuote
		m.capitalMu.Unlock()
		return q, true
	}
	m.capitalMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	mkt, err := client.Market(ctx, epic)
	if err != nil || mkt.Bid <= 0 || mkt.Offer <= 0 {
		return ForexQuote{}, false
	}
	mid := capitalMid(mkt.Bid, mkt.Offer)
	spread := 0.0
	if mid > 0 {
		spread = (mkt.Offer - mkt.Bid) / mid * 100
	}
	q := ForexQuote{Bid: mkt.Bid, Ask: mkt.Offer, Mid: mid, SpreadPct: spread, Source: "Capital.com " + epic, FetchedAt: time.Now()}
	m.capitalMu.Lock()
	m.capitalQuote = q
	m.capitalQuoteAt = time.Now()
	m.capitalMu.Unlock()
	return q, true
}

func (m *MarketClient) capitalXAUCandles(tf string, limit int) ([]Candle, bool) {
	client, epic := m.capitalFeed()
	if client == nil || client.APIKey == "" {
		return nil, false
	}
	key := epic + ":" + tf
	m.capitalMu.Lock()
	if ce, ok := m.capitalCandles[key]; ok && time.Since(ce.fetchedAt) < capitalCandleTTL && len(ce.candles) >= 20 {
		out := append([]Candle(nil), ce.candles...)
		m.capitalMu.Unlock()
		return out, true
	}
	m.capitalMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	candles, err := client.Candles(ctx, epic, tf, limit)
	if err != nil || len(candles) < 20 {
		return nil, false
	}
	m.capitalMu.Lock()
	m.capitalCandles[key] = candleCacheEntry{fetchedAt: time.Now(), candles: candles}
	m.capitalMu.Unlock()
	return append([]Candle(nil), candles...), true
}

// isForexMarketClosed returns true during standard Forex weekend closure:
// Friday 22:00 UTC through Sunday 22:00 UTC.
func isForexMarketClosed(nowSec int64) bool {
	t := time.Unix(nowSec, 0).UTC()
	wd := t.Weekday()
	hr := t.Hour()
	if wd == time.Saturday {
		return true
	}
	if wd == time.Friday && hr >= 22 {
		return true
	}
	if wd == time.Sunday && hr < 22 {
		return true
	}
	return false
}

// GetXAUQuote fetches live XAUUSD bid/ask with consistent price basis:
// Primary: OKX XAUT-USDT (1:1 Troy Oz Gold, CORS-open, matches OKX candles).
// Fallback 1: Kraken PAXGUSD (1:1 Troy Oz Gold, CORS-open, matches Kraken candles).
// Fallback 2: Swissquote Forex XAU/USD institutional BBO.
func (m *MarketClient) GetXAUQuote() (ForexQuote, error) {
	if q, ok := m.capitalXAUQuote(); ok {
		return q, nil
	}
	if q, err := m.fetchOKXXAUTQuote(); err == nil && q.Mid > 0 {
		return q, nil
	}
	if q, err := m.fetchKrakenPAXGQuote(); err == nil && q.Mid > 0 {
		return q, nil
	}
	if q, err := m.fetchSwissquoteXAUQuote(); err == nil && q.Mid > 0 {
		return q, nil
	}
	return ForexQuote{}, fmt.Errorf("sem cotação ao vivo para XAUUSD")
}

func (m *MarketClient) fetchOKXXAUTQuote() (ForexQuote, error) {
	u := m.okxBase + "/api/v5/market/ticker?instId=XAUT-USDT"
	var resp struct {
		Code string `json:"code"`
		Data []struct {
			Last  string `json:"last"`
			BidPx string `json:"bidPx"`
			AskPx string `json:"askPx"`
		} `json:"data"`
	}
	if err := m.getJSON(u, false, &resp); err != nil {
		return ForexQuote{}, err
	}
	if len(resp.Data) == 0 {
		return ForexQuote{}, fmt.Errorf("okx empty ticker")
	}
	d := resp.Data[0]
	bid, _ := strconv.ParseFloat(d.BidPx, 64)
	ask, _ := strconv.ParseFloat(d.AskPx, 64)
	last, _ := strconv.ParseFloat(d.Last, 64)
	if bid <= 0 {
		bid = last
	}
	if ask <= 0 {
		ask = last
	}
	if bid <= 0 || ask <= 0 {
		return ForexQuote{}, fmt.Errorf("okx invalid prices")
	}
	mid := (bid + ask) / 2.0
	sp := math.Max(0, (ask-bid)/mid*100.0)
	// Ensure realistic minimum CFD spread (~$0.25/oz / ~0.007%)
	if sp < 0.007 {
		sp = 0.007
	}
	return ForexQuote{
		Bid:       bid,
		Ask:       ask,
		Mid:       mid,
		SpreadPct: round2(sp),
		Source:    "OKX XAUT/USD",
		FetchedAt: time.Now(),
	}, nil
}

func (m *MarketClient) fetchKrakenPAXGQuote() (ForexQuote, error) {
	u := m.krakenBase + "/0/public/Ticker?pair=PAXGUSD"
	var resp struct {
		Error  []string `json:"error"`
		Result map[string]struct {
			A []string `json:"a"`
			B []string `json:"b"`
			C []string `json:"c"`
		} `json:"result"`
	}
	if err := m.getJSON(u, false, &resp); err != nil {
		return ForexQuote{}, err
	}
	for _, v := range resp.Result {
		var ask, bid, last float64
		if len(v.A) > 0 {
			ask, _ = strconv.ParseFloat(v.A[0], 64)
		}
		if len(v.B) > 0 {
			bid, _ = strconv.ParseFloat(v.B[0], 64)
		}
		if len(v.C) > 0 {
			last, _ = strconv.ParseFloat(v.C[0], 64)
		}
		if bid <= 0 {
			bid = last
		}
		if ask <= 0 {
			ask = last
		}
		if bid > 0 && ask > 0 {
			mid := (bid + ask) / 2.0
			sp := math.Max(0.007, (ask-bid)/mid*100.0)
			return ForexQuote{
				Bid:       bid,
				Ask:       ask,
				Mid:       mid,
				SpreadPct: round2(sp),
				Source:    "Kraken PAXG/USD",
				FetchedAt: time.Now(),
			}, nil
		}
	}
	return ForexQuote{}, fmt.Errorf("kraken empty ticker")
}

func (m *MarketClient) fetchSwissquoteXAUQuote() (ForexQuote, error) {
	u := m.swissquoteBase + "/public-quotes/bboquotes/instrument/XAU/USD"
	var resp []struct {
		SpreadProfilePrices []struct {
			SpreadProfile string  `json:"spreadProfile"`
			Bid           float64 `json:"bid"`
			Ask           float64 `json:"ask"`
		} `json:"spreadProfilePrices"`
	}
	if err := m.getJSON(u, false, &resp); err != nil {
		return ForexQuote{}, err
	}
	for _, item := range resp {
		for _, p := range item.SpreadProfilePrices {
			if p.Bid > 0 && p.Ask > 0 {
				mid := (p.Bid + p.Ask) / 2.0
				sp := math.Max(0.007, (p.Ask-p.Bid)/mid*100.0)
				return ForexQuote{
					Bid:       p.Bid,
					Ask:       p.Ask,
					Mid:       mid,
					SpreadPct: round2(sp),
					Source:    "Swissquote XAU/USD",
					FetchedAt: time.Now(),
				}, nil
			}
		}
	}
	return ForexQuote{}, fmt.Errorf("swissquote empty quote")
}

// GetXAUCandles fetches 1h, 15m, or 5m OHLCV candles for XAUUSD.
// Primary: OKX XAUT-USDT. Fallback: Kraken PAXGUSD.
func (m *MarketClient) GetXAUCandles(tf string, limit int) ([]Candle, error) {
	key := "XAUUSD:" + tf
	ttl := 45 * time.Second
	if tf == "1h" {
		ttl = 2 * time.Minute
	} else if tf == "5m" {
		ttl = 25 * time.Second
	}

	if capCandles, ok := m.capitalXAUCandles(tf, limit); ok {
		return capCandles, nil
	}

	m.cacheMu.RLock()
	if ce, ok := m.candleCache[key]; ok && time.Since(ce.fetchedAt) < ttl && len(ce.candles) >= 20 {
		out := make([]Candle, len(ce.candles))
		copy(out, ce.candles)
		m.cacheMu.RUnlock()
		return out, nil
	}
	m.cacheMu.RUnlock()

	var candles []Candle
	var err error
	candles, err = m.fetchOKXXAUTCandles(tf, limit)
	if err != nil || len(candles) < 20 {
		var fb []Candle
		fb, err = m.fetchKrakenPAXGCandles(tf, limit)
		if err == nil && len(fb) >= 20 {
			candles = fb
		}
	}
	if len(candles) < 20 {
		m.cacheMu.RLock()
		if ce, ok := m.candleCache[key]; ok && len(ce.candles) > 0 {
			out := make([]Candle, len(ce.candles))
			copy(out, ce.candles)
			m.cacheMu.RUnlock()
			return out, nil
		}
		m.cacheMu.RUnlock()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("poucas velas XAUUSD (%s)", tf)
	}

	m.cacheMu.Lock()
	m.candleCache[key] = candleCacheEntry{fetchedAt: time.Now(), candles: candles}
	m.cacheMu.Unlock()
	return candles, nil
}

func (m *MarketClient) fetchOKXXAUTCandles(tf string, limit int) ([]Candle, error) {
	bar := "15m"
	stepSec := int64(900)
	switch tf {
	case "1h":
		bar = "1H"
		stepSec = 3600
	case "5m":
		bar = "5m"
		stepSec = 300
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	u := fmt.Sprintf("%s/api/v5/market/candles?instId=XAUT-USDT&bar=%s&limit=%d", m.okxBase, bar, limit)
	var resp struct {
		Code string     `json:"code"`
		Data [][]string `json:"data"`
	}
	if err := m.getJSON(u, false, &resp); err != nil {
		return nil, err
	}
	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("okx empty candles")
	}
	out := make([]Candle, 0, len(resp.Data))
	for _, row := range resp.Data {
		if len(row) < 7 {
			continue
		}
		tsMs, err := strconv.ParseInt(row[0], 10, 64)
		if err != nil || tsMs <= 0 {
			continue
		}
		o, _ := strconv.ParseFloat(row[1], 64)
		h, _ := strconv.ParseFloat(row[2], 64)
		l, _ := strconv.ParseFloat(row[3], 64)
		c, _ := strconv.ParseFloat(row[4], 64)
		v, _ := strconv.ParseFloat(row[6], 64) // volCcy (USD volume)
		if c <= 0 {
			continue
		}
		out = append(out, Candle{
			TS:     tsMs / 1000,
			Open:   o,
			High:   h,
			Low:    l,
			Close:  c,
			Volume: v,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return normalizeAndFillCandles(out, stepSec), nil
}

func (m *MarketClient) fetchKrakenPAXGCandles(tf string, limit int) ([]Candle, error) {
	interval := 15
	stepSec := int64(900)
	switch tf {
	case "1h":
		interval = 60
		stepSec = 3600
	case "5m":
		interval = 5
		stepSec = 300
	}
	u := fmt.Sprintf("%s/0/public/OHLC?pair=PAXGUSD&interval=%d", m.krakenBase, interval)
	var resp struct {
		Error  []string        `json:"error"`
		Result map[string]any  `json:"result"`
	}
	if err := m.getJSON(u, false, &resp); err != nil {
		return nil, err
	}
	var rows []any
	for k, v := range resp.Result {
		if k == "last" {
			continue
		}
		if arr, ok := v.([]any); ok {
			rows = arr
			break
		}
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("kraken empty ohlc")
	}
	out := make([]Candle, 0, len(rows))
	for _, r := range rows {
		arr, ok := r.([]any)
		if !ok || len(arr) < 7 {
			continue
		}
		tsF, _ := arr[0].(float64)
		o := parseAnyFloat(arr[1])
		h := parseAnyFloat(arr[2])
		l := parseAnyFloat(arr[3])
		c := parseAnyFloat(arr[4])
		v := parseAnyFloat(arr[6]) * c // convert oz volume to USD volume
		if tsF <= 0 || c <= 0 {
			continue
		}
		out = append(out, Candle{
			TS:     int64(tsF),
			Open:   o,
			High:   h,
			Low:    l,
			Close:  c,
			Volume: v,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return normalizeAndFillCandles(out, stepSec), nil
}

func parseAnyFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	default:
		return 0
	}
}
