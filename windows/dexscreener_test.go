package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func dexTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token-boosts/top/v1", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"chainId": "solana", "tokenAddress": "MintGood111111111111111111111111111111111"},
			{"chainId": "bsc", "tokenAddress": "0xdead"},
			{"chainId": "solana", "tokenAddress": "So11111111111111111111111111111111111111112"},
			{"chainId": "solana", "tokenAddress": "MintLow1111111111111111111111111111111111"},
			{"chainId": "solana", "tokenAddress": "MintRug1111111111111111111111111111111111"},
		})
	})
	mux.HandleFunc("/token-profiles/latest/v1", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"chainId": "solana", "tokenAddress": "MintGood111111111111111111111111111111111"},
			{"chainId": "solana", "tokenAddress": "MintAlt11111111111111111111111111111111111"},
		})
	})
	mux.HandleFunc("/latest/dex/tokens/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"pairs": []map[string]any{
			pairJSON("MintGood111111111111111111111111111111111", "GOOD", "PairGood111", 250000, 800000, 40, 10, 4.2, "0.12"),
			pairJSON("MintGood111111111111111111111111111111111", "GOOD", "PairGoodThin", 1000, 800000, 40, 10, 4.2, "0.12"),
			pairJSON("MintLow1111111111111111111111111111111111", "LOW", "PairLow1111", 12000, 800000, 40, 10, 1.0, "0.02"),
			pairJSON("MintRug1111111111111111111111111111111111", "RUG", "PairRug1111", 250000, 800000, 40, 10, 8.0, "0.40"),
			pairJSON("MintAlt11111111111111111111111111111111111", "ALT", "PairAlt1111", 90000, 150000, 12, 10, -1.5, "0.05"),
			map[string]any{"chainId": "ethereum", "pairAddress": "0xabc", "priceUsd": "1", "baseToken": map[string]string{"address": "MintGood111111111111111111111111111111111", "symbol": "GOOD"}, "liquidity": map[string]float64{"usd": 9999999}},
		}})
	})
	mux.HandleFunc("/latest/dex/search", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "q=") {
			t.Errorf("search sem query")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"pairs": []map[string]any{
			pairJSON("MintSearch1111111111111111111111111111111", "SRCH", "PairSearch1", 180000, 400000, 30, 8, 2.0, "0.08"),
			map[string]any{"chainId": "base", "pairAddress": "0x1", "priceUsd": "1", "baseToken": map[string]string{"address": "0x2", "symbol": "NOPE"}, "liquidity": map[string]float64{"usd": 10}},
		}})
	})
	mux.HandleFunc("/v1/tokens/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "MintRug") {
			_, _ = w.Write([]byte(`{"rugged":true,"score":2500,"risks":[{"level":"danger"}]}`))
			return
		}
		if strings.Contains(r.URL.Path, "MintAlt") {
			_, _ = w.Write([]byte(`{"rugged":false,"score":200,"risks":[{"level":"warn"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"rugged":false,"score":1,"risks":[]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func pairJSON(mint, sym, pair string, liq, vol float64, buys, sells int, chg float64, px string) map[string]any {
	return map[string]any{
		"chainId": "solana", "pairAddress": pair, "priceUsd": px,
		"baseToken":   map[string]string{"address": mint, "symbol": sym, "name": sym},
		"liquidity":   map[string]float64{"usd": liq},
		"volume":      map[string]float64{"h24": vol},
		"txns":        map[string]any{"h1": map[string]int{"buys": buys, "sells": sells}},
		"priceChange": map[string]float64{"h1": chg},
		"marketCap":   1000000,
	}
}

func testDexClient(srv *httptest.Server) *DexScreenerClient {
	c := NewDexScreenerClient()
	c.BaseURL = srv.URL
	c.RugCheckURL = srv.URL
	c.HTTPClient = srv.Client()
	c.rugClient = srv.Client()
	return c
}

func TestDexScreenerDiscoveryFiltersAndRugDanger(t *testing.T) {
	srv := dexTestServer(t)
	c := testDexClient(srv)
	got, err := c.ScanTop(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("esperava GOOD e ALT, veio %+v", got)
	}
	bySym := map[string]DexCandidate{}
	for _, g := range got {
		bySym[g.Symbol] = g
	}
	good, ok := bySym["GOOD"]
	if !ok {
		t.Fatalf("GOOD ausente: %+v", got)
	}
	if good.PairAddress != "PairGood111" {
		t.Fatalf("deveria escolher o pool de maior liquidez, veio %s", good.PairAddress)
	}
	if good.RugStatus != "safe" || good.RugLabel != "Seguro" {
		t.Fatalf("rug GOOD: %+v", good)
	}
	if good.DexURL != "https://dexscreener.com/solana/PairGood111" || good.GmgnURL == "" {
		t.Fatalf("links: %+v", good)
	}
	alt := bySym["ALT"]
	if alt.RugStatus != "warn" || alt.RugLabel != "Atenção" {
		t.Fatalf("ALT deveria ficar com Atenção: %+v", alt)
	}
	if _, bad := bySym["RUG"]; bad {
		t.Fatal("token danger do RugCheck não pode entrar no top")
	}
	if _, low := bySym["LOW"]; low {
		t.Fatal("liquidez abaixo de 50k não pode entrar")
	}

	// Cache: segunda chamada sem force não precisa do servidor.
	srv.Close()
	cached, err := c.ScanTop(context.Background(), false)
	if err != nil || len(cached) != 2 {
		t.Fatalf("cache de 3 min falhou: %v %+v", err, cached)
	}
}

func TestDexSearchSolanaOnly(t *testing.T) {
	srv := dexTestServer(t)
	c := testDexClient(srv)
	got, err := c.Search(context.Background(), "SRCH")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Symbol != "SRCH" || got[0].Mint == "" {
		t.Fatalf("busca: %+v", got)
	}
}

func TestDexOpenPositionSurvivesRotation(t *testing.T) {
	e := &Engine{
		universe: "memecoins",
		pairs:    map[string]*PairSnapshot{},
		dexMeta:  map[string]DexCandidate{},
	}
	first := DexCandidate{Symbol: "HOLDME", Mint: "MintHold111111111111111111111111111111111", PairAddress: "PairHold", PriceUSD: 1, LiquidityUSD: 80000, Volume24hUSD: 200000, Buys1h: 20, Sells1h: 5, RugStatus: "safe", RugLabel: "Seguro"}
	e.applyDexScan([]DexCandidate{first}, nil)
	e.positions = []Position{{ID: "p1", Symbol: "HOLDME", Mint: first.Mint, AssetClass: AssetClassSolana}}

	next := DexCandidate{Symbol: "NEWONE", Mint: "MintNew1111111111111111111111111111111111", PairAddress: "PairNew", PriceUSD: 2, LiquidityUSD: 90000, Volume24hUSD: 300000, Buys1h: 22, Sells1h: 4, RugStatus: "safe"}
	e.applyDexScan([]DexCandidate{next}, nil)

	toks := e.universeTokensLocked()
	seen := map[string]bool{}
	for _, tok := range toks {
		seen[tok.Symbol] = true
	}
	if !seen["HOLDME"] {
		t.Fatal("posição aberta saiu do radar na rotação")
	}
	if !seen["NEWONE"] {
		t.Fatal("novo token do radar não entrou")
	}
	if !seen["WIF"] {
		t.Fatal("memecoin principal sumiu")
	}
}

func TestBuyPressureAdjustBound(t *testing.T) {
	if got := buyPressureAdjust(70, 80, 20); got != 73 {
		t.Fatalf("pressão compradora forte: %d", got)
	}
	if got := buyPressureAdjust(70, 10, 90); got != 67 {
		t.Fatalf("pressão vendedora forte: %d", got)
	}
}
