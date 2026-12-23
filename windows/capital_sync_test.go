package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func capitalMarketServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/session" {
			w.Header().Set("CST", "cst-token")
			w.Header().Set("X-SECURITY-TOKEN", "sec-token")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"accountId":"acc"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/accounts":
			_, _ = w.Write([]byte(`{"accounts":[{"accountId":"acc","preferred":true,"currency":"USD","balance":{"balance":1000.61,"deposit":999.98,"available":999.98,"profitLoss":0.63}}]}`))
		case r.URL.Path == "/api/v1/markets/GOLD":
			_, _ = w.Write([]byte(`{"instrument":{"epic":"GOLD","marginFactor":5},"dealingRules":{"minDealSize":{"value":0.1},"minSizeIncrement":{"value":0.1}},"snapshot":{"bid":3579.54,"offer":3580.04,"marketStatus":"TRADEABLE"}}`))
		case r.URL.Path == "/api/v1/prices/GOLD":
			_, _ = w.Write([]byte(capitalPriceFixture()))
		case r.URL.Path == "/api/v1/confirms/ref-1":
			_, _ = w.Write([]byte(`{"dealStatus":"ACCEPTED","dealId":"deal-9","level":3582.39}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func capitalPriceFixture() string {
	body := `{"prices":[`
	start := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 24; i++ {
		if i > 0 {
			body += ","
		}
		ts := start.Add(time.Duration(i) * 15 * time.Minute).Format("2006-01-02T15:04:05")
		px := 3570.0 + float64(i)
		body += fmt.Sprintf(`{"snapshotTimeUTC":"%s","openPrice":{"bid":%.2f,"ask":%.2f},"closePrice":{"bid":%.2f,"ask":%.2f},"highPrice":{"bid":%.2f,"ask":%.2f},"lowPrice":{"bid":%.2f,"ask":%.2f},"lastTradedVolume":10}`,
			ts, px, px+0.5, px+0.2, px+0.7, px+0.4, px+0.9, px-0.3, px+0.2)
	}
	return body + `]}`
}

func TestCapitalQuoteAndCandleParsing(t *testing.T) {
	srv := capitalMarketServer(t)
	c := newCapitalTestClient(srv)
	mkt, err := c.Market(context.Background(), "GOLD")
	if err != nil {
		t.Fatal(err)
	}
	if mkt.Bid != 3579.54 || mkt.Offer != 3580.04 {
		t.Fatalf("cotação GOLD inesperada: %+v", mkt)
	}
	mid := capitalMid(mkt.Bid, mkt.Offer)
	if mid < 3579.7 || mid > 3579.9 {
		t.Fatalf("mid GOLD %.4f", mid)
	}
	candles, err := c.Candles(context.Background(), "GOLD", "15m", 24)
	if err != nil {
		t.Fatal(err)
	}
	if len(candles) != 24 || candles[0].Close <= 0 || candles[len(candles)-1].High < candles[len(candles)-1].Low {
		t.Fatalf("velas Capital.com inválidas: n=%d last=%+v", len(candles), candles[len(candles)-1])
	}

	market := NewMarketClient()
	market.SetCapitalFeed(c, "GOLD")
	q, err := market.GetXAUQuote()
	if err != nil || q.Source != "Capital.com GOLD" || q.Bid != 3579.54 {
		t.Fatalf("feed Capital.com não usado: %+v err=%v", q, err)
	}
}

func TestCapitalEquityDoesNotDoubleCountPnL(t *testing.T) {
	if got := capitalEquity(1000.61, 999.98, 0.63); got != 1000.61 {
		t.Fatalf("equity oficial deveria ser 1000.61, veio %.2f", got)
	}
	if got := capitalEquity(999.98, 999.98, 0.63); got != 1000.61 {
		t.Fatalf("quando balance é Funds, equity deveria somar P&L uma vez, veio %.2f", got)
	}
	srv := capitalMarketServer(t)
	c := newCapitalTestClient(srv)
	acc, err := c.Accounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if acc.Equity != 1000.61 || acc.Balance != 1000.61 {
		t.Fatalf("Accounts equity %.2f balance %.2f", acc.Equity, acc.Balance)
	}

	e := &Engine{
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		tradeMode:     TradeModeReal,
		cashUSD:       8.66,
		startingUSD:   8.66,
		realStartUSD:  8.66,
		realEquityUSD: 8.66,
		capitalCfg:    CapitalConfig{APIKey: "cap-key", Identifier: "user@mail.com", Password: "pw", Demo: true, LiveEnabled: true, Epic: "GOLD"},
		pairs:         map[string]*PairSnapshot{},
		cooldownUntil: map[string]int64{},
		positions: []Position{{
			Symbol: "XAUUSD", Side: SideShort, AssetClass: AssetClassForex,
			EntryPrice: 3568.45, CurrentPrice: 3568.45, Qty: 1, CostUSD: 100, UnrealizedUSD: 1.34,
		}},
	}
	e.noteCapitalAccountLocked(acc)
	st := e.Status()
	if st.RealEquityUSD != 1000.61 {
		t.Fatalf("SALDO Capital.com deveria ser equity 1000.61 sem P&L local, veio %.2f", st.RealEquityUSD)
	}
	if st.RealStartingUSD != 1000.61 {
		t.Fatalf("baseline MEXC 8.66 deveria reiniciar no saldo Capital.com, veio %.2f", st.RealStartingUSD)
	}
	if st.RealPnLUSD != 0 {
		t.Fatalf("P&L da sessão deveria zerar após trocar o baseline, veio %.2f", st.RealPnLUSD)
	}
}

func TestCapitalFillPriceSync(t *testing.T) {
	e := &Engine{
		positions: []Position{{
			ID: "pos-gold", Symbol: "XAUUSD", Side: SideShort, AssetClass: AssetClassForex,
			EntryPrice: 3568.45, CurrentPrice: 3568.45, PeakPrice: 3568.45,
			StopLoss: 3568.45 * 1.01, TakeProfit: 3568.45 * 0.98,
		}},
	}
	sl, tp := e.applyCapitalFill("pos-gold", 3582.39)
	pos := e.positions[0]
	if pos.EntryPrice != 3582.39 {
		t.Fatalf("entry deveria ser o fill Capital.com 3582.39, veio %.2f", pos.EntryPrice)
	}
	if sl <= pos.EntryPrice || tp >= pos.EntryPrice {
		t.Fatalf("SL/TP SHORT deveriam ser relativos ao fill: sl=%.2f tp=%.2f", sl, tp)
	}
	srv := capitalMarketServer(t)
	c := newCapitalTestClient(srv)
	conf, err := c.Confirm(context.Background(), "ref-1")
	if err != nil || conf.Level != 3582.39 || conf.DealID != "deal-9" {
		t.Fatalf("confirm fill: %+v err=%v", conf, err)
	}
}
