package main

import "time"

type TokenConfig struct {
	Symbol   string `json:"symbol"`
	Mint     string `json:"mint"`
	Decimals int    `json:"decimals"`
	Pool     string `json:"pool"`
	Group    string `json:"group"` // "majors", "memecoins", "both"
}

type Candle struct {
	TS     int64   `json:"ts"`
	Open   float64 `json:"open"`
	High   float64 `json:"high"`
	Low    float64 `json:"low"`
	Close  float64 `json:"close"`
	Volume float64 `json:"volume"`
}

type QuoteResult struct {
	InAmount       int64   `json:"in_amount"`
	OutAmount      int64   `json:"out_amount"`
	Price          float64 `json:"price"`
	PriceImpactPct float64 `json:"price_impact_pct"`
	Route          string  `json:"route"`
	Fallback       bool    `json:"fallback"`
}

type ChartAnalysis struct {
	Score        int     `json:"score"`         // 0..100
	Verdict      string  `json:"verdict"`       // COMPRAR, AGUARDAR, EVITAR, MANTER, VENDER
	Trend1h      string  `json:"trend_1h"`      // Alta, Lateral, Baixa
	Structure15m string  `json:"structure_15m"` // Alta, Lateral, Baixa
	Support      float64 `json:"support"`
	Resistance   float64 `json:"resistance"`
	DistSuppPct  float64 `json:"dist_supp_pct"`
	DistResPct   float64 `json:"dist_res_pct"`
	RRRatio      float64 `json:"rr_ratio"`
	Pattern      string  `json:"pattern"`
	RSI15m       float64 `json:"rsi_15m"`
	RSI5m        float64 `json:"rsi_5m"`
	VolRatio     float64 `json:"vol_ratio"`
	ATR15mPct    float64 `json:"atr_15m_pct"`
	SpreadPct    float64 `json:"spread_pct"`
	SpreadOK     bool    `json:"spread_ok"`
	Reason       string  `json:"reason"`
	ShouldBuy    bool    `json:"should_buy"`
	ShouldSell   bool    `json:"should_sell"`
	SellReason   string  `json:"sell_reason"`
	SLPct        float64 `json:"sl_pct"`
	TPPct        float64 `json:"tp_pct"`
	TrailActPct  float64 `json:"trail_act_pct"`
	TrailDistPct float64 `json:"trail_dist_pct"`
	MaxHoldMin   int     `json:"max_hold_min"`
}

type Position struct {
	ID             string  `json:"id"`
	Symbol         string  `json:"symbol"`
	Mint           string  `json:"mint"`
	Decimals       int     `json:"decimals"`
	Qty            float64 `json:"qty"`
	EntryPrice     float64 `json:"entry_price"`
	CurrentPrice   float64 `json:"current_price"`
	PeakPrice      float64 `json:"peak_price"`
	CostUSD        float64 `json:"cost_usd"`
	StopLoss       float64 `json:"stop_loss"`
	TakeProfit     float64 `json:"take_profit"`
	TrailActPct    float64 `json:"trail_act_pct"`
	TrailDistPct   float64 `json:"trail_dist_pct"`
	TrailingActive bool    `json:"trailing_active"`
	MaxHoldMin     int     `json:"max_hold_min"`
	OpenedAt       int64   `json:"opened_at"`
	Strategy       string  `json:"strategy"`
	Route          string  `json:"route"`
	Reason         string  `json:"reason"`
	UnrealizedUSD  float64 `json:"unrealized_usd"`
	UnrealizedPct  float64 `json:"unrealized_pct"`
}

type TradeRecord struct {
	ID          string  `json:"id"`
	Symbol      string  `json:"symbol"`
	Side        string  `json:"side"`
	Strategy    string  `json:"strategy"`
	EntryPrice  float64 `json:"entry_price"`
	ExitPrice   float64 `json:"exit_price"`
	CostUSD     float64 `json:"cost_usd"`
	ProceedsUSD float64 `json:"proceeds_usd"`
	PnLUSD      float64 `json:"pnl_usd"`
	PnLPct      float64 `json:"pnl_pct"`
	FeeUSD      float64 `json:"fee_usd"`
	ExitReason  string  `json:"exit_reason"`
	Route       string  `json:"route"`
	OpenedAt    int64   `json:"opened_at"`
	ClosedAt    int64   `json:"closed_at"`
}

type FeedEvent struct {
	ID     string `json:"id"`
	TS     int64  `json:"ts"`
	Badge  string `json:"badge"`  // BUY, SELL, STOP, SKIP, FILTER, SCAN
	Symbol string `json:"symbol"` // $WIF, $BONK, etc.
	Detail string `json:"detail"`
	Value  string `json:"value"` // $20.00, +$0.22, SKIP, BLOQ
	Tone   string `json:"tone"`  // green, red, gray, blue
}

type BannerState struct {
	Kind string `json:"kind"` // scan, buy, sell, stop
	Text string `json:"text"`
	TS   int64  `json:"ts"`
}

type PairSnapshot struct {
	Symbol        string         `json:"symbol"`
	Mint          string         `json:"mint"`
	Group         string         `json:"group"`
	Price         float64        `json:"price"`
	ChangePct     float64        `json:"change_pct"`
	SpreadPct     float64        `json:"spread_pct"`
	SpreadBlocked bool           `json:"spread_blocked"`
	Regime        string         `json:"regime"`
	ADX           float64        `json:"adx"`
	RSI           float64        `json:"rsi"`
	SignalNote    string         `json:"signal_note"`
	Readiness     float64        `json:"readiness"` // 0..100 (mirrors Analysis.Score)
	HasPosition   bool           `json:"has_position"`
	Candles       []Candle       `json:"candles"`
	Analysis      *ChartAnalysis `json:"analysis,omitempty"`
	UpdatedAt     int64          `json:"updated_at"`
}

type Counters struct {
	Analyzed int `json:"analyzed"`
	Skipped  int `json:"skipped"`
	Blocked  int `json:"blocked"`
	Trades   int `json:"trades"`
}

type PersistedState struct {
	CashUSD        float64          `json:"cash_usd"`
	StartingUSD    float64          `json:"starting_usd"`
	Universe       string           `json:"universe"`                 // "memecoins", "majors", "all"
	Mode           string           `json:"mode,omitempty"`           // "chart" (v3.0); legacy modes migrate gracefully
	Strategy       string           `json:"strategy,omitempty"`       // legacy field ignored on load
	Profile        string           `json:"profile,omitempty"`        // "conservative", "medium", "aggressive"
	Positions      []Position       `json:"positions"`
	Trades         []TradeRecord    `json:"trades"`
	Feed           []FeedEvent      `json:"feed"`
	Counters       Counters         `json:"counters"`
	Banner         BannerState      `json:"banner"`
	CooldownUntil  map[string]int64 `json:"cooldown_until,omitempty"`
	SessionStartTS int64            `json:"session_start_ts"`
	Version        int              `json:"version"` // 3 = v3.0 Análise Gráfica
}

type StatusResponse struct {
	Running        bool           `json:"running"`
	Universe       string         `json:"universe"`
	Mode           string         `json:"mode"`
	Profile        string         `json:"profile"`
	SolGateOK      bool           `json:"sol_gate_ok"`
	SolGateNote    string         `json:"sol_gate_note"`
	CashUSD        float64        `json:"cash_usd"`
	EquityUSD      float64        `json:"equity_usd"`
	StartingUSD    float64        `json:"starting_usd"`
	TotalPnLUSD    float64        `json:"total_pnl_usd"`
	Multiple       float64        `json:"multiple"`
	SessionStartTS int64          `json:"session_start_ts"`
	ServerTimeTS   int64          `json:"server_time_ts"`
	LastCycleTS    int64          `json:"last_cycle_ts"`
	CycleCount     int            `json:"cycle_count"`
	ActiveStage    string         `json:"active_stage"` // Scout, Filter, Analyst, Sniper, Exit, Idle
	Connected      bool           `json:"connected"`
	LastError      string         `json:"last_error"`
	Banner         BannerState    `json:"banner"`
	Counters       Counters       `json:"counters"`
	Pairs          []PairSnapshot `json:"pairs"`
	Positions      []Position     `json:"positions"`
	Trades         []TradeRecord  `json:"trades"`
	Feed           []FeedEvent    `json:"feed"`
}

const (
	USDCMint        = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v"
	USDCDecimals    = 6
	StartingBalance = 100.0
	MinStartingUSD  = 10.0
	MaxStartingUSD  = 1000000.0
	TradeSizeUSD    = 20.0
	MaxOpenPos      = 2
	ExtraSlipBps    = 5.0
	SolanaFeeUSD    = 0.0033
	StateVersion    = 3
	ChartMode       = "chart"
)

var AllTokens = []TokenConfig{
	// Verified safety-passed memecoins
	{Symbol: "WIF", Mint: "EKpQGSJtjMFqKZ9KQanSqYXRcF8fBopzLHYxdM65zcjm", Decimals: 6, Pool: "EP2ib6dYdEeqD8MfE2ezHCxX3kP3K2eLKkirfPm5eyMx", Group: "memecoins"},
	{Symbol: "FARTCOIN", Mint: "9BB6NFEcjBCtnNLFko2FqVQBq8HHM13kCyYcdQbgpump", Decimals: 6, Pool: "Bzc9NZfMqkXR6fz1DBph7BDf9BroyEf6pnzESP7v5iiw", Group: "memecoins"},
	{Symbol: "BOME", Mint: "ukHH6c7mMyiWCf1b9pnWe25TSpkDDt3H5pQZgZ74J82", Decimals: 6, Pool: "DSUvc5qf5LJHHV5e2tD184ixotSnCnwj7i4jJa4Xsrmt", Group: "memecoins"},
	{Symbol: "BONK", Mint: "DezXAZ8z7PnrnRJjz3wXBoRgixCa6xjnB7YaB1pPB263", Decimals: 5, Pool: "5zpyutJu9ee6jFymDGoK7F6S5Kczqtc9FomP3ueKuyA9", Group: "both"},
	{Symbol: "POPCAT", Mint: "7GCihgDB8fe6KNjn2MYtkzZcRjQy3t9GHdC8uHYmW2hr", Decimals: 9, Pool: "FRhB8L7Y9Qq41qZXYLtC2nw8An1RJfLLxRF2x9RwLLMo", Group: "memecoins"},
	{Symbol: "MEW", Mint: "MEW1gQWJ3nEXg2qgERiKu7FAFj79PHvQVREQUzScPP5", Decimals: 5, Pool: "879F697iuDJGMevRkRcnW21fcXiAeLJK1ffsw2ATebce", Group: "memecoins"},
	// Majors
	{Symbol: "SOL", Mint: "So11111111111111111111111111111111111111112", Decimals: 9, Pool: "Czfq3xZZDmsdGdUyrNLtRhGc47cXcZtLG4crryfu44zE", Group: "majors"},
	{Symbol: "JUP", Mint: "JUPyiwrYJFskUPiHa7hkeR8VUtAeFoSYbKedZNsDvCN", Decimals: 6, Pool: "HfgjZDmexhFVD28Vkb1NbQwWeXP3uDcVTLPjSGHmRHhL", Group: "majors"},
	{Symbol: "RAY", Mint: "4k3Dyjzvzp8eMZWUXbBCjEvwSkkk59S5iCNLY3QrkX6R", Decimals: 6, Pool: "6UmmUiYoBjSrhakAobJw8BvkmJtDVxaeBtbt7rxWo1mg", Group: "majors"},
}

func tokensForUniverse(univ string) []TokenConfig {
	out := make([]TokenConfig, 0, len(AllTokens))
	for _, t := range AllTokens {
		switch univ {
		case "majors":
			if t.Group == "majors" || t.Group == "both" {
				out = append(out, t)
			}
		case "all":
			out = append(out, t)
		default: // "memecoins"
			if t.Group == "memecoins" || t.Group == "both" {
				out = append(out, t)
			}
		}
	}
	return out
}

func findToken(sym string) (TokenConfig, bool) {
	for _, t := range AllTokens {
		if t.Symbol == sym {
			return t, true
		}
	}
	return TokenConfig{}, false
}

func nowUnix() int64 {
	return time.Now().Unix()
}
