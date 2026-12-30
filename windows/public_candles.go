package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func (e *Engine) fetchPublicCapitalChart(tok TokenConfig) chartFetchResult {
	res := chartFetchResult{}
	sym := tok.Symbol
	if sym == "" {
		sym = tok.Epic
	}
	c1h, err1 := e.market.GetPublicCapitalCandles(sym, "1h", 72)
	c15, err2 := e.market.GetPublicCapitalCandles(sym, "15m", 72)
	c5, _ := e.market.GetPublicCapitalCandles(sym, "5m", 72)
	if err1 != nil || err2 != nil || len(c1h) < 16 || len(c15) < 16 {
		return res
	}
	res.c1h, res.c15m, res.c5m, res.haveData = c1h, c15, c5, true
	res.spreadPct, res.spreadOK = 0.04, true
	return res
}

func (m *MarketClient) ResolveSolanaPool(mint string) string {
	if mint == "" {
		return ""
	}
	u := fmt.Sprintf("%s/networks/solana/tokens/%s/pools?page=1", m.geckoBase, url.PathEscape(mint))
	var raw struct {
		Data []struct {
			Attributes struct {
				Address string `json:"address"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := m.getJSON(u, true, &raw); err != nil || len(raw.Data) == 0 {
		return ""
	}
	return raw.Data[0].Attributes.Address
}

func capitalPublicSpec(symbol string) (kind, id string, ok bool) {
	switch strings.ToUpper(symbol) {
	case "XAUUSD", "GOLD":
		return "xau", "XAUUSD", true
	case "XAGUSD", "SILVER":
		return "okxidx", "XAG-USD", true
	case "OIL", "OIL_CRUDE":
		return "okxidx", "CL-USD", true
	case "EURUSD":
		return "kraken", "EURUSD", true
	case "GBPUSD":
		return "kraken", "GBPUSD", true
	case "USDJPY":
		return "kraken", "USDJPY", true
	case "US100":
		return "okxidx", "US100-USD", true
	case "US500":
		return "okxidx", "US500-USD", true
	case "BTCUSD":
		return "okx", "BTC-USDT", true
	case "ETHUSD":
		return "okx", "ETH-USDT", true
	case "SOLUSD":
		return "okx", "SOL-USDT", true
	default:
		return "", "", false
	}
}

func (m *MarketClient) GetPublicCapitalCandles(symbol, tf string, limit int) ([]Candle, error) {
	kind, id, ok := capitalPublicSpec(symbol)
	if !ok {
		return nil, fmt.Errorf("sem fonte pública para %s", symbol)
	}
	if kind == "xau" {
		return m.GetXAUCandles(tf, limit)
	}
	if limit < 20 {
		limit = 20
	}
	if kind == "kraken" {
		interval := 15
		if tf == "1h" {
			interval = 60
		} else if tf == "5m" {
			interval = 5
		}
		u := fmt.Sprintf("%s/0/public/OHLC?pair=%s&interval=%d", m.krakenBase, url.QueryEscape(id), interval)
		var raw struct {
			Error  []string                   `json:"error"`
			Result map[string]json.RawMessage `json:"result"`
		}
		if err := m.getJSON(u, false, &raw); err != nil {
			return nil, err
		}
		if len(raw.Error) > 0 {
			return nil, fmt.Errorf("%s", strings.Join(raw.Error, "; "))
		}
		var rows [][]any
		for key, blob := range raw.Result {
			if key == "last" {
				continue
			}
			if json.Unmarshal(blob, &rows) == nil {
				break
			}
		}
		out := make([]Candle, 0, len(rows))
		for _, r := range rows {
			if len(r) < 5 {
				continue
			}
			ts := int64(asFloat(r[0]))
			out = append(out, Candle{TS: ts, Open: asFloat(r[1]), High: asFloat(r[2]), Low: asFloat(r[3]), Close: asFloat(r[4]), Volume: asFloat(r[6])})
		}
		if len(out) > limit {
			out = out[len(out)-limit:]
		}
		return out, nil
	}
	bar := "15m"
	if tf == "1h" {
		bar = "1H"
	} else if tf == "5m" {
		bar = "5m"
	}
	path := "/api/v5/market/candles"
	if kind == "okxidx" {
		path = "/api/v5/market/index-candles"
	}
	u := fmt.Sprintf("%s%s?instId=%s&bar=%s&limit=%d", m.okxBase, path, url.QueryEscape(id), bar, limit)
	var raw struct {
		Code string     `json:"code"`
		Data [][]string `json:"data"`
	}
	if err := m.getJSON(u, false, &raw); err != nil {
		return nil, err
	}
	if raw.Code != "" && raw.Code != "0" {
		return nil, fmt.Errorf("OKX %s", raw.Code)
	}
	out := make([]Candle, 0, len(raw.Data))
	for i := len(raw.Data) - 1; i >= 0; i-- {
		r := raw.Data[i]
		if len(r) < 5 {
			continue
		}
		ts, _ := strconv.ParseInt(r[0], 10, 64)
		vol := 0.0
		if len(r) > 5 {
			vol, _ = strconv.ParseFloat(r[5], 64)
		}
		out = append(out, Candle{
			TS: ts / 1000, Open: parseF(r[1]), High: parseF(r[2]), Low: parseF(r[3]), Close: parseF(r[4]), Volume: vol,
		})
	}
	return out, nil
}

func asFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	case json.Number:
		f, _ := n.Float64()
		return f
	default:
		return 0
	}
}

func parseF(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}
