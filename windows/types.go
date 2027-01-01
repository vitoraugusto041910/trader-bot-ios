package main

import "time"

type TokenConfig struct {
	Symbol     string `json:"symbol"`
	Mint       string `json:"mint"`
	Decimals   int    `json:"decimals"`
	Pool       string `json:"pool"`
	Group      string `json:"group"`       // "majors", "memecoins", "both", "forex"
	AssetClass string `json:"asset_class"` // "solana" or "forex"
	Epic       string `json:"epic,omitempty"`
	Venue      string `json:"venue,omitempty"`
}

func (t TokenConfig) IsForex() bool {
	return t.AssetClass == AssetClassForex || t.Group == "forex" || t.Symbol == "XAUUSD"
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
	Score        int     `json:"score"` // 0..100
	ShortScore   int     `json:"short_score,omitempty"`
	Direction    string  `json:"direction,omitempty"` // "LONG", "SHORT", or ""
	Verdict      string  `json:"verdict"`             // COMPRAR, SHORT, AGUARDAR, EVITAR, MANTER, VENDER, FECHAR
	Trend1h      string  `json:"trend_1h"`            // Alta, Lateral, Baixa
	Structure15m string  `json:"structure_15m"`       // Alta, Lateral, Baixa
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
	ShouldShort  bool    `json:"should_short"`
	ShouldSell   bool    `json:"should_sell"`
	SellReason   string  `json:"sell_reason"`
	SLPct        float64 `json:"sl_pct"`
	TPPct        float64 `json:"tp_pct"`
	TrailActPct  float64 `json:"trail_act_pct"`
	TrailDistPct float64 `json:"trail_dist_pct"`
	MaxHoldMin   int     `json:"max_hold_min"`
	ForexClosed  bool    `json:"forex_closed,omitempty"`
}

type Position struct {
	ID                string      `json:"id"`
	Symbol            string      `json:"symbol"`
	Mint              string      `json:"mint"`
	Decimals          int         `json:"decimals"`
	Side              string      `json:"side"`        // "LONG" or "SHORT"
	AssetClass        string      `json:"asset_class"` // "solana" or "forex"
	Leverage          float64     `json:"leverage"`    // 1.0 for spot, 2/3/5 for Forex CFD
	NotionalUSD       float64     `json:"notional_usd"`
	Qty               float64     `json:"qty"`
	EntryPrice        float64     `json:"entry_price"`
	CurrentPrice      float64     `json:"current_price"`
	PeakPrice         float64     `json:"peak_price"` // highest for LONG, lowest for SHORT
	TroughPrice       float64     `json:"trough_price,omitempty"`
	EntrySnap         JournalSnap `json:"entry_snap,omitempty"`
	CostUSD           float64     `json:"cost_usd"` // margin / cash committed
	StopLoss          float64     `json:"stop_loss"`
	TakeProfit        float64     `json:"take_profit"`
	TrailActPct       float64     `json:"trail_act_pct"`
	TrailDistPct      float64     `json:"trail_dist_pct"`
	TrailingActive    bool        `json:"trailing_active"`
	BreakevenLocked   bool        `json:"breakeven_locked,omitempty"`
	ProfitTrailLocked bool        `json:"profit_trail_locked,omitempty"`
	MaxHoldMin        int         `json:"max_hold_min"`
	OpenedAt          int64       `json:"opened_at"`
	Strategy          string      `json:"strategy"`
	Route             string      `json:"route"`
	Reason            string      `json:"reason"`
	NewsImpact        int         `json:"news_impact,omitempty"`
	NewsHeadline      string      `json:"news_headline,omitempty"`
	Venue             string      `json:"venue,omitempty"`
	RiskLevel         string      `json:"risk_level,omitempty"`
	Epic              string      `json:"epic,omitempty"`
	UnrealizedUSD     float64     `json:"unrealized_usd"`
	UnrealizedPct     float64     `json:"unrealized_pct"`
	LiqPrice          float64     `json:"liq_price,omitempty"` // v3.2: preço de liquidação (margem isolada, XAUUSD alavancado)
}

func (p Position) NormalizedSide() string {
	if p.Side == SideShort {
		return SideShort
	}
	return SideLong
}

func (p Position) IsForex() bool {
	return p.AssetClass == AssetClassForex || p.Symbol == "XAUUSD"
}

type TradeRecord struct {
	ID          string  `json:"id"`
	Symbol      string  `json:"symbol"`
	Side        string  `json:"side"`
	AssetClass  string  `json:"asset_class,omitempty"`
	Leverage    float64 `json:"leverage,omitempty"`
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
	Badge  string `json:"badge"`  // BUY, SHORT, SELL, STOP, SKIP, FILTER, SCAN
	Symbol string `json:"symbol"` // $WIF, XAUUSD, etc.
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
	AssetClass    string         `json:"asset_class"`
	Price         float64        `json:"price"`
	ChangePct     float64        `json:"change_pct"`
	SpreadPct     float64        `json:"spread_pct"`
	SpreadBlocked bool           `json:"spread_blocked"`
	ForexClosed   bool           `json:"forex_closed,omitempty"`
	Regime        string         `json:"regime"`
	ADX           float64        `json:"adx"`
	RSI           float64        `json:"rsi"`
	SignalNote    string         `json:"signal_note"`
	Readiness     float64        `json:"readiness"` // 0..100 (mirrors Analysis.Score)
	HasPosition   bool           `json:"has_position"`
	PositionSide  string         `json:"position_side,omitempty"`
	Candles       []Candle       `json:"candles"`
	LiveTimeframe string         `json:"live_timeframe,omitempty"`
	LiveTickAt    int64          `json:"live_tick_at,omitempty"`
	Analysis      *ChartAnalysis `json:"analysis,omitempty"`
	UpdatedAt     int64          `json:"updated_at"`
	Dynamic       bool           `json:"dynamic,omitempty"`
	Pool          string         `json:"pool,omitempty"`
	LiquidityUSD  float64        `json:"liquidity_usd,omitempty"`
	Volume24hUSD  float64        `json:"volume_24h_usd,omitempty"`
	MarketCapUSD  float64        `json:"market_cap_usd,omitempty"`
	Buys1h        int            `json:"buys_1h,omitempty"`
	Sells1h       int            `json:"sells_1h,omitempty"`
	RugStatus     string         `json:"rug_status,omitempty"`
	RugLabel      string         `json:"rug_label,omitempty"`
	ChartError    string         `json:"chart_error,omitempty"`
	DexURL        string         `json:"dex_url,omitempty"`
	GmgnURL       string         `json:"gmgn_url,omitempty"`
}

type Counters struct {
	Analyzed int `json:"analyzed"`
	Skipped  int `json:"skipped"`
	Blocked  int `json:"blocked"`
	Trades   int `json:"trades"`
}

type PersistedState struct {
	CashUSD                  float64          `json:"cash_usd"`
	StartingUSD              float64          `json:"starting_usd"`
	Universe                 string           `json:"universe"`           // "memecoins", "majors", "all", "forex"
	Mode                     string           `json:"mode,omitempty"`     // "chart"
	Strategy                 string           `json:"strategy,omitempty"` // legacy field ignored on load
	Profile                  string           `json:"profile,omitempty"`  // "conservative", "medium", "aggressive"
	SelectedAsset            *TokenConfig     `json:"selected_asset,omitempty"`
	Positions                []Position       `json:"positions"`
	Trades                   []TradeRecord    `json:"trades"`
	Feed                     []FeedEvent      `json:"feed"`
	Counters                 Counters         `json:"counters"`
	Banner                   BannerState      `json:"banner"`
	CooldownUntil            map[string]int64 `json:"cooldown_until,omitempty"`
	SessionStartTS           int64            `json:"session_start_ts"`
	ForexLeverage            float64          `json:"forex_leverage,omitempty"` // v3.2: 0 = Auto (perfil), ou 5/10/20/50/100/1000
	MEXC                     MEXCConfig       `json:"mexc,omitempty"`           // v3.4: chaves ficam só no disco local
	Capital                  CapitalConfig    `json:"capital,omitempty"`
	MEXCDayKey               string           `json:"mexc_day_key,omitempty"`
	MEXCDayStartEquity       float64          `json:"mexc_day_start_equity,omitempty"`
	DexWatch                 []DexCandidate   `json:"dex_watch,omitempty"`
	DailyProfitTargetUSD     float64          `json:"daily_profit_target_usd,omitempty"`
	DailyProfitSmartTrailing *bool            `json:"daily_profit_smart_trailing,omitempty"`
	DailyProfitPeakUSD       float64          `json:"daily_profit_peak_usd,omitempty"`
	DailyProfitPeakDay       string           `json:"daily_profit_peak_day,omitempty"`
	ProfitTrailDay           string           `json:"profit_trail_day,omitempty"`
	ProfitFloorUSD           float64          `json:"profit_floor_usd,omitempty"`
	ProfitLockDay            string           `json:"profit_lock_day,omitempty"`
	ProfitResumeDay          string           `json:"profit_resume_day,omitempty"`
	ProfitNotifyDay          string           `json:"profit_notify_day,omitempty"`
	ProfitHitPnL             float64          `json:"profit_hit_pnl,omitempty"`
	TradeMode                string           `json:"trade_mode,omitempty"`
	RealStartUSD             float64          `json:"real_start_usd,omitempty"`
	RealDayKey               string           `json:"real_day_key,omitempty"`
	RealEquityUSD            float64          `json:"real_equity_usd,omitempty"`
	NewsMode                 string           `json:"news_mode,omitempty"`
	NewsFiredKey             string           `json:"news_fired_key,omitempty"`
	Version                  int              `json:"version"` // 4 = v3.1 Análise Gráfica + XAUUSD Forex/MT5
}

type StatusResponse struct {
	Running                  bool           `json:"running"`
	Universe                 string         `json:"universe"`
	Mode                     string         `json:"mode"`
	Profile                  string         `json:"profile"`
	SolGateOK                bool           `json:"sol_gate_ok"`
	SolGateNote              string         `json:"sol_gate_note"`
	ForexClosed              bool           `json:"forex_closed"`
	MT5BridgeURL             string         `json:"mt5_bridge_url,omitempty"`
	ForexLeverage            float64        `json:"forex_leverage"`           // v3.2: configuração (0 = Auto)
	ForexLeverageEff         float64        `json:"forex_leverage_effective"` // v3.2: alavancagem das novas posições XAUUSD
	CashUSD                  float64        `json:"cash_usd"`
	EquityUSD                float64        `json:"equity_usd"`
	StartingUSD              float64        `json:"starting_usd"`
	TotalPnLUSD              float64        `json:"total_pnl_usd"`
	Multiple                 float64        `json:"multiple"`
	SessionStartTS           int64          `json:"session_start_ts"`
	ServerTimeTS             int64          `json:"server_time_ts"`
	LastCycleTS              int64          `json:"last_cycle_ts"`
	CycleCount               int            `json:"cycle_count"`
	ActiveStage              string         `json:"active_stage"` // Scout, Filter, Analyst, Sniper, Exit, Idle
	Connected                bool           `json:"connected"`
	LastError                string         `json:"last_error"`
	Banner                   BannerState    `json:"banner"`
	Counters                 Counters       `json:"counters"`
	Pairs                    []PairSnapshot `json:"pairs"`
	Positions                []Position     `json:"positions"`
	Trades                   []TradeRecord  `json:"trades"`
	Feed                     []FeedEvent    `json:"feed"`
	MEXC                     MEXCStatus     `json:"mexc"`
	Capital                  CapitalStatus  `json:"capital"`
	RealBroker               string         `json:"real_broker,omitempty"`
	DexRadar                 DexRadarStatus `json:"dex_radar"`
	Radar                    []RadarRow     `json:"radar,omitempty"`
	SelectedAsset            *TokenConfig   `json:"selected_asset,omitempty"`
	DailyProfitTargetUSD     float64        `json:"daily_profit_target_usd"`
	DailyProfitSmartTrailing bool           `json:"daily_profit_smart_trailing"`
	DailyPnLUSD              float64        `json:"daily_pnl_usd"`
	DailyProfitPeakUSD       float64        `json:"daily_profit_peak_usd"`
	ProfitLocked             bool           `json:"profit_locked"`
	ProfitTrailing           bool           `json:"profit_trailing"`
	ProfitFloorUSD           float64        `json:"profit_floor_usd"`
	ProfitResumedToday       bool           `json:"profit_resumed_today"`
	TradeMode                string         `json:"trade_mode"`
	RealEquityUSD            float64        `json:"real_equity_usd"`
	RealStartingUSD          float64        `json:"real_starting_usd"`
	RealPnLUSD               float64        `json:"real_pnl_usd"`
	News                     NewsStatus     `json:"news"`
	SimRunning               bool           `json:"sim_running"`
	RealRunning              bool           `json:"real_running"`
	ViewMode                 string         `json:"view_mode,omitempty"`
}

const (
	USDCMint         = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v"
	USDCDecimals     = 6
	StartingBalance  = 100.0
	MinStartingUSD   = 10.0
	MaxStartingUSD   = 1000000.0
	TradeSizeUSD     = 20.0
	MaxOpenPos       = 2
	ExtraSlipBps     = 5.0
	ForexSlipBps     = 1.5
	SolanaFeeUSD     = 0.0033
	StateVersion     = 5
	ChartMode        = "chart"
	DefaultMT5Port   = 8787
	AssetClassSolana = "solana"
	AssetClassForex  = "forex"
	SideLong         = "LONG"
	SideShort        = "SHORT"
)

var AllTokens = []TokenConfig{
	// Verified safety-passed memecoins
	{Symbol: "WIF", Mint: "EKpQGSJtjMFqKZ9KQanSqYXRcF8fBopzLHYxdM65zcjm", Decimals: 6, Pool: "EP2ib6dYdEeqD8MfE2ezHCxX3kP3K2eLKkirfPm5eyMx", Group: "memecoins", AssetClass: AssetClassSolana},
	{Symbol: "FARTCOIN", Mint: "9BB6NFEcjBCtnNLFko2FqVQBq8HHM13kCyYcdQbgpump", Decimals: 6, Pool: "Bzc9NZfMqkXR6fz1DBph7BDf9BroyEf6pnzESP7v5iiw", Group: "memecoins", AssetClass: AssetClassSolana},
	{Symbol: "BOME", Mint: "ukHH6c7mMyiWCf1b9pnWe25TSpkDDt3H5pQZgZ74J82", Decimals: 6, Pool: "DSUvc5qf5LJHHV5e2tD184ixotSnCnwj7i4jJa4Xsrmt", Group: "memecoins", AssetClass: AssetClassSolana},
	{Symbol: "BONK", Mint: "DezXAZ8z7PnrnRJjz3wXBoRgixCa6xjnB7YaB1pPB263", Decimals: 5, Pool: "5zpyutJu9ee6jFymDGoK7F6S5Kczqtc9FomP3ueKuyA9", Group: "both", AssetClass: AssetClassSolana},
	{Symbol: "POPCAT", Mint: "7GCihgDB8fe6KNjn2MYtkzZcRjQy3t9GHdC8uHYmW2hr", Decimals: 9, Pool: "FRhB8L7Y9Qq41qZXYLtC2nw8An1RJfLLxRF2x9RwLLMo", Group: "memecoins", AssetClass: AssetClassSolana},
	{Symbol: "MEW", Mint: "MEW1gQWJ3nEXg2qgERiKu7FAFj79PHvQVREQUzScPP5", Decimals: 5, Pool: "879F697iuDJGMevRkRcnW21fcXiAeLJK1ffsw2ATebce", Group: "memecoins", AssetClass: AssetClassSolana},
	// Majors
	{Symbol: "SOL", Mint: "So11111111111111111111111111111111111111112", Decimals: 9, Pool: "Czfq3xZZDmsdGdUyrNLtRhGc47cXcZtLG4crryfu44zE", Group: "majors", AssetClass: AssetClassSolana},
	{Symbol: "JUP", Mint: "JUPyiwrYJFskUPiHa7hkeR8VUtAeFoSYbKedZNsDvCN", Decimals: 6, Pool: "HfgjZDmexhFVD28Vkb1NbQwWeXP3uDcVTLPjSGHmRHhL", Group: "majors", AssetClass: AssetClassSolana},
	{Symbol: "RAY", Mint: "4k3Dyjzvzp8eMZWUXbBCjEvwSkkk59S5iCNLY3QrkX6R", Decimals: 6, Pool: "6UmmUiYoBjSrhakAobJw8BvkmJtDVxaeBtbt7rxWo1mg", Group: "majors", AssetClass: AssetClassSolana},
	// Forex / Ouro (XAUUSD)
	{Symbol: "XAUUSD", Mint: "XAUUSD", Decimals: 2, Pool: "XAUT-USDT", Group: "forex", AssetClass: AssetClassForex},
}

func tokensForUniverse(univ string) []TokenConfig {
	out := make([]TokenConfig, 0, len(AllTokens))
	for _, t := range AllTokens {
		switch univ {
		case "forex":
			if t.IsForex() {
				out = append(out, t)
			}
		case "majors":
			if !t.IsForex() && (t.Group == "majors" || t.Group == "both") {
				out = append(out, t)
			}
		case "all", "auto":
			out = append(out, t)
		default: // "memecoins"
			if !t.IsForex() && (t.Group == "memecoins" || t.Group == "both") {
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

func displaySymbol(sym string) string {
	if sym == "XAUUSD" {
		return "XAUUSD"
	}
	return "$" + sym
}

func nowUnix() int64 {
	return time.Now().Unix()
}
