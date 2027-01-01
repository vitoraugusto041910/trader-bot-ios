package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Engine struct {
	mu             sync.RWMutex
	clock          func() time.Time // injectable clock for deterministic time-sensitive signals
	market         *MarketClient
	statePath      string
	serverURL      string
	running        bool
	universe       string  // "memecoins", "majors", "all"
	mode           string  // "chart" (v3.0 Análise Gráfica)
	profile        string  // "conservative", "medium", "aggressive"
	forexLeverage  float64 // v3.2: 0 = Auto (perfil), ou 5/10/20/50/100/1000
	pumpCfg        PumpSettings
	solGateOK      bool
	solGateNote    string
	cashUSD        float64
	startingUSD    float64
	positions      []Position
	trades         []TradeRecord
	feed           []FeedEvent
	counters       Counters
	banner         BannerState
	cooldownUntil  map[string]int64
	sessionStartTS int64
	lastCycleTS    int64
	cycleCount     int
	activeStage    string
	connected      bool
	lastError      string
	pairs          map[string]*PairSnapshot
	cycleMu        sync.Mutex
	stopCh         chan struct{}
	wakeCh         chan struct{}
	idSeq          int64

	mexcCfg            MEXCConfig
	mexcClient         *MEXCClient
	mexcConnected      bool
	mexcAvailable      float64
	mexcEquity         float64
	mexcOpenCount      int
	mexcLastError      string
	mexcLastSyncAt     int64
	mexcLogs           []MEXCLogEntry
	mexcDayKey         string
	mexcDayStartEquity float64

	capitalCfg          CapitalConfig
	capitalClient       *CapitalClient
	capitalConnected    bool
	capitalAvailable    float64
	capitalBalance      float64
	capitalEquity       float64
	capitalCurrency     string
	capitalMinDeal      float64
	capitalSizeStep     float64
	capitalLeverage     float64
	capitalBid          float64
	capitalOffer        float64
	capitalMarketStatus string
	capitalOpenCount    int
	capitalLastError    string
	capitalLastSyncAt   int64
	capitalLogs         []MEXCLogEntry

	dex           *DexScreenerClient
	dynTokens     []TokenConfig
	watchedTokens []TokenConfig
	dexMeta       map[string]DexCandidate
	dexRadar      DexRadarStatus
	dexScanAt     time.Time
	radar         []RadarRow
	selectedAsset *TokenConfig
	paperWSArmed  bool
	universeAt    time.Time

	dailyProfitTarget float64
	profitSmart       bool
	profitLockDay     string
	profitResumeDay   string
	profitNotifyDay   string
	profitHitPnL      float64
	profitClosing     bool
	profitPeakUSD     float64
	profitPeakDay     string
	profitTrailDay    string
	profitFloorUSD    float64

	tradeMode     string
	realStartUSD  float64
	realDayKey    string
	realEquityUSD float64
	realBalanceAt time.Time

	newsMode         string
	news             *newsCache
	newsEvents       []NewsEvent
	newsRefKey       string
	newsRefPrice     float64
	newsFiredKey     string
	newsHunterBypass bool
	newsLastPrice    float64

	desk *Desk
}

func NewEngine() *Engine {
	e := &Engine{
		market:        NewMarketClient(),
		statePath:     resolveStatePath(),
		running:       false,
		universe:      "all",
		mode:          ChartMode,
		profile:       DefaultProfile,
		solGateOK:     true,
		solGateNote:   "Análise Gráfica multi-tempo (1h · 15m · 5m)",
		cashUSD:       StartingBalance,
		startingUSD:   StartingBalance,
		activeStage:   "Idle",
		cooldownUntil: make(map[string]int64),
		banner: BannerState{
			Kind: "scan",
			Text: "Análise Gráfica v3.1 (Solana + Ouro XAUUSD) · pronto · clique em Iniciar bot",
			TS:   nowUnix(),
		},
		sessionStartTS: nowUnix(),
		pairs:          make(map[string]*PairSnapshot, len(AllTokens)),
		stopCh:         make(chan struct{}),
		wakeCh:         make(chan struct{}, 4),
	}
	for _, t := range AllTokens {
		e.pairs[t.Symbol] = &PairSnapshot{
			Symbol:     t.Symbol,
			Mint:       t.Mint,
			Group:      t.Group,
			AssetClass: t.AssetClass,
			Regime:     "Carregando",
			SignalNote: "buscando velas 1h/15m/5m...",
			Readiness:  0,
		}
	}
	e.mexcCfg = normalizeMEXCConfig(MEXCConfig{})
	e.mexcClient = NewMEXCClient("", "")
	e.dex = NewDexScreenerClient()
	e.dexMeta = map[string]DexCandidate{}
	e.profitSmart = true
	e.tradeMode = TradeModePaper
	e.newsMode = NewsModeShield
	e.news = &newsCache{url: NewsCalendarURL, client: &http.Client{Timeout: 8 * time.Second}}
	e.loadState()
	go e.backgroundLoop()
	go e.RefreshMarketOnly()
	return e
}

func resolveStatePath() string {
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		testFile := filepath.Join(dir, ".solana_trader_write_test")
		if f, err := os.Create(testFile); err == nil {
			f.Close()
			os.Remove(testFile)
			return filepath.Join(dir, "solana_trader_state.json")
		}
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		cfgDir = os.TempDir()
	}
	appDir := filepath.Join(cfgDir, "SolanaTrader")
	_ = os.MkdirAll(appDir, 0o755)
	return filepath.Join(appDir, "solana_trader_state.json")
}

func (e *Engine) SetServerURL(u string) {
	e.mu.Lock()
	e.serverURL = strings.TrimRight(u, "/")
	e.mu.Unlock()
}

func (e *Engine) mt5BridgeURL() string {
	base := e.serverURL
	if base == "" {
		base = fmt.Sprintf("http://127.0.0.1:%d", DefaultMT5Port)
	}
	return base + "/api/mt5/signal"
}

func (e *Engine) nextID(prefix string) string {
	e.idSeq++
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixMilli(), e.idSeq)
}

func (e *Engine) loadState() {
	data, err := os.ReadFile(e.statePath)
	if err != nil {
		return
	}
	var ps PersistedState
	if err := json.Unmarshal(data, &ps); err != nil {
		return
	}
	e.applyPersistedState(ps)
}

func (e *Engine) applyPersistedState(ps PersistedState) {
	if validSavedStartingUSD(ps.StartingUSD) {
		e.startingUSD = ps.StartingUSD
	}
	if ps.CashUSD >= 0 {
		e.cashUSD = ps.CashUSD
	}
	if ps.Universe == "memecoins" || ps.Universe == "majors" || ps.Universe == "all" || ps.Universe == "forex" || ps.Universe == "auto" {
		e.universe = ps.Universe
		if e.universe == "auto" {
			e.universe = "all"
		}
	}
	// v3.0: migrate any legacy mode/strategy cleanly to unified Chart Analysis mode
	e.mode = ChartMode
	e.profile = normalizeProfile(ps.Profile)
	e.forexLeverage = normalizeForexLeverageSetting(ps.ForexLeverage)
	if ps.Version < 2 {
		e.universe = "all"
	}
	for i := range ps.Positions {
		if ps.Positions[i].Side == "" {
			ps.Positions[i].Side = SideLong
		}
		if ps.Positions[i].AssetClass == "" {
			if ps.Positions[i].Symbol == "XAUUSD" {
				ps.Positions[i].AssetClass = AssetClassForex
			} else {
				ps.Positions[i].AssetClass = AssetClassSolana
			}
		}
		if ps.Positions[i].Leverage <= 0 {
			ps.Positions[i].Leverage = 1.0
		}
		if !ps.Positions[i].IsForex() {
			spotCoinTo1x(&ps.Positions[i])
		} else if ps.Positions[i].NotionalUSD <= 0 {
			ps.Positions[i].NotionalUSD = ps.Positions[i].CostUSD * ps.Positions[i].Leverage
		}
		if ps.Positions[i].IsForex() {
			ps.Positions[i].LiqPrice = ps.Positions[i].liqPrice()
		} else {
			ps.Positions[i].LiqPrice = 0
		}
	}
	e.positions = ps.Positions
	e.trades = ps.Trades
	e.seedJournalLocked()
	e.feed = ps.Feed
	e.counters = ps.Counters
	if ps.CooldownUntil != nil {
		e.cooldownUntil = ps.CooldownUntil
	}
	if ps.Banner.Text != "" && ps.Version >= StateVersion {
		e.banner = ps.Banner
	}
	if ps.SessionStartTS > 0 {
		e.sessionStartTS = ps.SessionStartTS
	}
	e.mexcCfg = normalizeMEXCConfig(ps.MEXC)
	e.mexcDayKey = ps.MEXCDayKey
	e.mexcDayStartEquity = ps.MEXCDayStartEquity
	if e.mexcClient == nil {
		e.mexcClient = NewMEXCClient(e.mexcCfg.APIKey, e.mexcCfg.SecretKey)
	} else {
		e.mexcClient.APIKey = e.mexcCfg.APIKey
		e.mexcClient.SecretKey = e.mexcCfg.SecretKey
	}
	e.watchedTokens = nil
	if ps.SelectedAsset != nil && ps.SelectedAsset.Symbol != "" {
		target := *ps.SelectedAsset
		e.selectedAsset = &target
		e.ensurePairLocked(target, e.dexMeta[target.Symbol], target.Venue == "dex" || target.Venue == "pump.fun" || target.Venue == "phantom")
	}
	if e.dexMeta == nil {
		e.dexMeta = map[string]DexCandidate{}
	}
	for _, c := range ps.DexWatch {
		tok := candidateToken(c)
		e.watchedTokens = append(e.watchedTokens, tok)
		e.dexMeta[tok.Symbol] = c
		e.ensurePairLocked(tok, c, true)
	}
	e.migratePumpWatchLocked()
	e.dailyProfitTarget = ps.DailyProfitTargetUSD
	e.profitSmart = true
	if ps.DailyProfitSmartTrailing != nil {
		e.profitSmart = *ps.DailyProfitSmartTrailing
	}
	e.profitPeakUSD = ps.DailyProfitPeakUSD
	e.profitPeakDay = ps.DailyProfitPeakDay
	e.profitTrailDay = ps.ProfitTrailDay
	e.profitFloorUSD = ps.ProfitFloorUSD
	e.profitLockDay = ps.ProfitLockDay
	e.profitResumeDay = ps.ProfitResumeDay
	e.profitNotifyDay = ps.ProfitNotifyDay
	e.profitHitPnL = ps.ProfitHitPnL
	e.refreshProfitDayLocked(profitNow())
	if e.profitLockedLocked(profitNow()) {
		e.running = false
	}
	e.tradeMode = normalizeTradeMode(ps.TradeMode)
	e.realStartUSD = ps.RealStartUSD
	e.realDayKey = ps.RealDayKey
	e.realEquityUSD = ps.RealEquityUSD
	e.capitalCfg = normalizeCapitalConfig(ps.Capital)
	if ps.Capital.APIKey == "" && ps.Capital.Identifier == "" && ps.Capital.Epic == "" {
		e.capitalCfg.Demo = true
	}
	if e.capitalClient == nil {
		e.capitalClient = NewCapitalClient(e.capitalCfg)
	}
	if e.tradeMode == TradeModeReal && !e.realBrokerReadyLocked() {
		e.tradeMode = TradeModePaper
	}
	e.mexcCfg.LiveEnabled = false
	if e.tradeMode != TradeModeReal {
		e.capitalCfg.LiveEnabled = false
	}
	if ps.NewsMode != "" {
		e.newsMode = normalizeNewsMode(ps.NewsMode)
	} else {
		e.newsMode = NewsModeShield
	}
	e.newsFiredKey = ps.NewsFiredKey
}

func (e *Engine) persistedSnapshotLocked() PersistedState {
	return PersistedState{
		CashUSD:                  e.cashUSD,
		StartingUSD:              e.startingUSD,
		Universe:                 e.universe,
		Mode:                     ChartMode,
		Profile:                  normalizeProfile(e.profile),
		SelectedAsset:            e.selectedAsset,
		Positions:                e.positions,
		Trades:                   e.trades,
		Feed:                     e.feed,
		Counters:                 e.counters,
		Banner:                   e.banner,
		CooldownUntil:            e.cooldownUntil,
		SessionStartTS:           e.sessionStartTS,
		ForexLeverage:            normalizeForexLeverageSetting(e.forexLeverage),
		MEXC:                     e.mexcCfg,
		Capital:                  e.capitalCfg,
		MEXCDayKey:               e.mexcDayKey,
		MEXCDayStartEquity:       e.mexcDayStartEquity,
		DexWatch:                 e.watchedCandidatesLocked(),
		DailyProfitTargetUSD:     e.dailyProfitTarget,
		DailyProfitSmartTrailing: boolPtr(e.profitSmart),
		DailyProfitPeakUSD:       e.profitPeakUSD,
		DailyProfitPeakDay:       e.profitPeakDay,
		ProfitTrailDay:           e.profitTrailDay,
		ProfitFloorUSD:           e.profitFloorUSD,
		ProfitLockDay:            e.profitLockDay,
		ProfitResumeDay:          e.profitResumeDay,
		ProfitNotifyDay:          e.profitNotifyDay,
		ProfitHitPnL:             e.profitHitPnL,
		TradeMode:                normalizeTradeMode(e.tradeMode),
		RealStartUSD:             e.realStartUSD,
		RealDayKey:               e.realDayKey,
		RealEquityUSD:            e.realEquityUSD,
		NewsMode:                 normalizeNewsMode(e.newsMode),
		NewsFiredKey:             e.newsFiredKey,
		Version:                  StateVersion,
	}
}

func (e *Engine) saveStateLocked() {
	if e.desk != nil {
		e.desk.saveFromLocked(e)
		return
	}
	ps := e.persistedSnapshotLocked()
	data, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return
	}
	tmp := e.statePath + ".tmp"
	// 0600: o arquivo passa a guardar a Secret Key da MEXC.
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, e.statePath)
	}
}

func (e *Engine) pushFeedLocked(badge, symbol, detail, value, tone string) {
	ev := FeedEvent{
		ID:     e.nextID("ev"),
		TS:     nowUnix(),
		Badge:  badge,
		Symbol: symbol,
		Detail: detail,
		Value:  value,
		Tone:   tone,
	}
	e.feed = append([]FeedEvent{ev}, e.feed...)
	if len(e.feed) > 80 {
		e.feed = e.feed[:80]
	}
}

func (e *Engine) setStage(stage string) {
	e.mu.Lock()
	e.activeStage = stage
	e.mu.Unlock()
}

func (e *Engine) Shutdown() {
	close(e.stopCh)
}

func (e *Engine) activeTokens() []TokenConfig {
	e.mu.RLock()
	u := e.universe
	e.mu.RUnlock()
	return tokensForUniverse(u)
}

func (e *Engine) modeLabel(mode string) string {
	return "Análise Gráfica (1h·15m·5m)"
}

// hasFreshOneSecondTape rejects a post-stop re-entry if the selected asset's
// actual 1s WebSocket feed is stale or has not accumulated a short lookback.
func hasFreshOneSecondTape(candles []Candle, now int64) bool {
	if len(candles) < 6 {
		return false
	}
	last := candles[len(candles)-1]
	if last.Close <= 0 || now-last.TS > 3 || last.TS > now+1 {
		return false
	}
	return last.TS-candles[0].TS >= 5
}

// oneSecondSelloff identifies a sharp 5s move down. Super-risky keeps its
// immediate first entry, but waits for this impulse to pass before re-entering.
func oneSecondSelloff(candles []Candle) bool {
	if len(candles) < 6 {
		return false
	}
	last := candles[len(candles)-1]
	cutoff := last.TS - 5
	base := candles[0]
	for _, c := range candles {
		if c.TS >= cutoff {
			base = c
			break
		}
	}
	if base.Close <= 0 || last.Close <= 0 || last.TS-base.TS < 4 {
		return false
	}
	return (last.Close-base.Close)/base.Close <= -0.01
}

// superRiskOneSecondTrend returns a confirmed direction from the selected asset's
// live 1s tape. A spot token can only enter LONG; a downtrend is used to sell an
// open token. Forex can enter in either direction.
func superRiskOneSecondTrend(candles []Candle, now int64, forex bool) string {
	if !hasFreshOneSecondTape(candles, now) {
		return ""
	}
	last := candles[len(candles)-1]
	base := candles[0]
	for _, c := range candles {
		if c.TS >= last.TS-5 {
			base = c
			break
		}
	}
	if base.Close <= 0 || last.Close <= 0 || last.TS-base.TS < 4 {
		return ""
	}
	movePct := (last.Close - base.Close) / base.Close * 100
	minMove := 0.20
	if forex {
		minMove = 0.025
	}
	up, down := 0, 0
	start := len(candles) - 4
	if start < 1 {
		start = 1
	}
	for _, c := range candles[start:] {
		if c.Close > c.Open {
			up++
		} else if c.Close < c.Open {
			down++
		}
	}
	if movePct >= minMove && up >= 2 {
		return SideLong
	}
	if movePct <= -minMove && down >= 2 {
		return SideShort
	}
	return ""
}

func isManualPosition(pos Position) bool {
	return strings.HasPrefix(pos.Strategy, "Manual")
}

func (e *Engine) backgroundLoop() {
	priceTicker := time.NewTicker(8 * time.Second)
	cycleTicker := time.NewTicker(35 * time.Second)
	defer priceTicker.Stop()
	defer cycleTicker.Stop()

	for {
		select {
		case <-e.stopCh:
			return
		case <-e.wakeCh:
			if e.isRunning() {
				e.RunCycle()
			} else {
				e.RefreshMarketOnly()
			}
		case <-priceTicker.C:
			e.RefreshPricesOnly()
		case <-cycleTicker.C:
			if e.isRunning() {
				e.RunCycle()
			} else {
				e.RefreshMarketOnly()
			}
		}
	}
}

func (e *Engine) isRunning() bool {
	e.mu.RLock()
	r := e.running
	e.mu.RUnlock()
	return r
}

func (e *Engine) Start() {
	e.mu.Lock()
	e.refreshProfitDayLocked(profitNow())
	locked := e.profitLockedLocked(profitNow())
	e.mu.Unlock()
	if locked {
		// O botão principal também libera a meta já batida hoje; senão o próximo tick pausa de novo.
		e.ResumeProfitTargetToday()
		return
	}
	e.mu.Lock()
	if !e.running {
		e.running = true
		p := profileFor(e.profile)
		e.banner = BannerState{
			Kind: "scan",
			Text: fmt.Sprintf("Análise Gráfica · %s · lendo 1h/15m/5m em velas fechadas", p.Label),
			TS:   nowUnix(),
		}
		e.pushFeedLocked("SCAN", "BOT", fmt.Sprintf("Bot iniciado · Análise Gráfica · %s", p.summary()), "LIVE", "blue")
		e.saveStateLocked()
	}
	e.mu.Unlock()
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

func (e *Engine) Stop() {
	e.mu.Lock()
	e.paperWSArmed = false
	if e.running {
		e.running = false
		e.activeStage = "Idle"
		e.banner = BannerState{
			Kind: "scan",
			Text: "Bot pausado · cotações e leitura do gráfico seguem ao vivo",
			TS:   nowUnix(),
		}
		e.pushFeedLocked("SCAN", "BOT", "Bot pausado pelo usuário", "PAUSA", "gray")
		e.saveStateLocked()
	}
	e.mu.Unlock()
}

// SetMode is retained for backward compatibility; v3.0 always uses unified Chart Analysis.
func (e *Engine) SetMode(mode string) error {
	e.mu.Lock()
	e.mode = ChartMode
	e.saveStateLocked()
	e.mu.Unlock()
	return nil
}

func (e *Engine) SetUniverse(univ string) error {
	if univ != "memecoins" && univ != "majors" && univ != "all" && univ != "forex" && univ != "auto" && univ != "pump" {
		return fmt.Errorf("universo inválido: %s", univ)
	}
	e.mu.Lock()
	e.universe = univ
	label := "Memecoins (6)"
	if univ == "majors" {
		label = "Majors (4)"
	} else if univ == "all" {
		label = "Todos (9)"
	} else if univ == "forex" {
		label = "Ouro (XAUUSD)"
	} else if univ == "auto" {
		label = "Automático (melhor do perfil)"
	}
	e.pushFeedLocked("SCAN", "PARES", "Universo: "+label, "OK", "blue")
	e.saveStateLocked()
	e.mu.Unlock()
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
	return nil
}

// SelectRadarAsset locks the scanner to one explicitly selected radar asset.
func (e *Engine) SelectRadarAsset(symbol, venue, mint string) (TokenConfig, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	venue = strings.ToLower(strings.TrimSpace(venue))
	mint = strings.TrimSpace(mint)
	if symbol == "" || (venue != "capital" && venue != "dex" && venue != "phantom" && venue != "pump.fun") {
		return TokenConfig{}, fmt.Errorf("invalid asset or venue")
	}

	e.mu.RLock()
	var row RadarRow
	found := false
	for _, candidate := range e.radar {
		if strings.EqualFold(candidate.Symbol, symbol) && candidate.Venue == venue && (mint == "" || candidate.Mint == mint) {
			row, found = candidate, true
			break
		}
	}
	e.mu.RUnlock()
	if !found {
		return TokenConfig{}, fmt.Errorf("asset not found in radar")
	}
	if row.RugStatus == "danger" {
		return TokenConfig{}, fmt.Errorf("RugCheck bloqueou este ativo")
	}
	if mint != "" && row.Mint != "" && mint != row.Mint {
		return TokenConfig{}, fmt.Errorf("o mint do ativo mudou; atualize o radar")
	}
	if venue == "dex" && row.Mint == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		matches, err := e.dexClient().Search(ctx, symbol)
		cancel()
		if err != nil || len(matches) == 0 {
			return TokenConfig{}, fmt.Errorf("could not resolve DEX asset mint")
		}
		best := matches[0]
		row.Mint, row.Pool, row.Decimals, row.RugStatus = best.Mint, best.PairAddress, best.Decimals, best.RugStatus
		if row.RugStatus == "danger" {
			return TokenConfig{}, fmt.Errorf("RugCheck bloqueou este ativo")
		}
	}
	if venue != "capital" && row.RugStatus == "" && row.Mint != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		rug := e.dexClient().RugSummary(ctx, row.Mint)
		cancel()
		row.RugStatus = rug.Level
		if row.RugStatus == "danger" {
			return TokenConfig{}, fmt.Errorf("RugCheck bloqueou este ativo")
		}
	}
	if venue != "capital" && row.Mint != "" && row.Pool == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		matches, err := e.dexClient().Search(ctx, row.Mint)
		cancel()
		if err == nil && len(matches) > 0 {
			row.Pool, row.Decimals = matches[0].PairAddress, matches[0].Decimals
		}
	}

	var tok TokenConfig
	if venue == "capital" {
		spec := capitalSpec{Epic: row.Epic, Symbol: symbol}
		for _, item := range capitalWatchlist {
			if item.Symbol == symbol || (row.Epic != "" && item.Epic == row.Epic) {
				spec = item
				break
			}
		}
		if spec.Epic == "" {
			return TokenConfig{}, fmt.Errorf("Capital instrument not found")
		}
		tok = capitalToken(spec)
	} else {
		if row.Mint == "" {
			return TokenConfig{}, fmt.Errorf("asset mint not found")
		}
		decimals := row.Decimals
		if decimals <= 0 {
			decimals = 6
		}
		tok = TokenConfig{Symbol: symbol, Mint: row.Mint, Decimals: decimals, Pool: row.Pool, Group: "memecoins", AssetClass: AssetClassSolana, Venue: venue}
	}

	e.mu.Lock()
	if e.dexMeta == nil {
		e.dexMeta = map[string]DexCandidate{}
	}
	if venue != "capital" {
		var meta DexCandidate
		for _, candidate := range e.dexMeta {
			if candidate.Mint == tok.Mint {
				meta = candidate
				break
			}
		}
		if existing, ok := e.lookupTokenLocked(tok.Symbol); ok && existing.Mint != tok.Mint {
			tok.Symbol = e.uniqueSymbolLocked(tok.Symbol, tok.Mint)
		}
		if meta.RugStatus == "danger" {
			e.mu.Unlock()
			return TokenConfig{}, fmt.Errorf("RugCheck bloqueou este ativo")
		}
		if tok.Pool == "" {
			tok.Pool = meta.PairAddress
		}
		if meta.Symbol == "" {
			meta = DexCandidate{Symbol: tok.Symbol, Mint: tok.Mint, PairAddress: tok.Pool, Decimals: tok.Decimals, Venue: venue, Stage: row.Category, RugStatus: row.RugStatus}
		} else {
			meta.Symbol = tok.Symbol
		}
		e.dexMeta[tok.Symbol] = meta
		e.dynTokens = appendToken(e.dynTokens, tok)
		e.watchedTokens = appendToken(e.watchedTokens, tok)
		e.ensurePairLocked(tok, meta, true)
	} else {
		e.ensurePairLocked(tok, DexCandidate{}, false)
	}
	target := tok
	e.selectedAsset = &target
	if ps := e.pairs[tok.Symbol]; ps != nil && len(ps.Candles) == 0 {
		ps.ChartError = "WebSocket 1s conectando para $" + tok.Symbol
	}
	e.pushFeedLocked("SCAN", displaySymbol(tok.Symbol), "Ativo selecionado no radar - somente este ativo sera varrido", "ATIVO", "blue")
	e.saveStateLocked()
	paper := !e.realModeLocked()
	armLivePaper := paper && normalizeProfile(e.profile) == ProfileSuperRisk
	if armLivePaper { e.paperWSArmed = true }
	running := e.running
	e.mu.Unlock()

	if paper && !armLivePaper {
		e.Start()
	} else if running {
		select {
		case e.wakeCh <- struct{}{}:
		default:
		}
	}
	return tok, nil
}

// ApplyPaperLiveTick accepts only the currently selected Paper target. It updates
// the 1s chart and evaluates existing protective exits on each real market tick.
func (e *Engine) ApplyPaperLiveTick(symbol, mint string, price float64, candles []Candle) error {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" || price <= 0 || math.IsNaN(price) || math.IsInf(price, 0) {
		return fmt.Errorf("invalid live price")
	}
	e.mu.Lock()
	if e.realModeLocked() || e.selectedAsset == nil || e.selectedAsset.Symbol != symbol || (e.selectedAsset.Mint != "" && e.selectedAsset.Mint != mint) {
		e.mu.Unlock()
		return fmt.Errorf("live tick is not for the selected Paper asset")
	}
	tok := *e.selectedAsset
	ps := e.pairs[symbol]
	if ps == nil {
		ps = &PairSnapshot{Symbol: symbol, Mint: tok.Mint, Group: tok.Group, AssetClass: tok.AssetClass}
		e.pairs[symbol] = ps
	}
	ps.Price = price
	ps.UpdatedAt = nowUnix()
	ps.LiveTickAt = ps.UpdatedAt
	ps.ChartError = ""
	if len(candles) > 90 { candles = candles[len(candles)-90:] }
	if len(candles) > 0 { ps.Candles = append([]Candle(nil), candles...); ps.SignalNote = "WebSocket ao vivo · candles de 1s · Simulação" }
	if len(candles) > 0 { ps.LiveTimeframe = "1s WS" }
	running := e.running
	prof := normalizeProfile(e.profile)
	armed := e.paperWSArmed
	open := false
	for _, pos := range e.positions { if pos.Symbol == symbol { open = true; break } }
	e.updatePositionsMarkLocked(map[string]float64{symbol: price})
	e.mu.Unlock()
	e.market.SetLivePrice(symbol, price)
	e.mu.RLock()
	paperStillActive := !e.realModeLocked()
	e.mu.RUnlock()
	if paperStillActive && running && open {
		e.checkExits(map[string]float64{symbol: price})
		if prof == ProfileSuperRisk {
			e.closeSuperRiskOnOneSecondTrend(tok, candles, price)
		}
		e.enforceDailyLossLimit()
	}
	if paperStillActive && running && !open && prof == ProfileSuperRisk {
		select { case e.wakeCh <- struct{}{}: default: }
	}
	if paperStillActive && !running && !open && armed && prof == ProfileSuperRisk {
		e.mu.Lock()
		if e.selectedAsset != nil && e.selectedAsset.Symbol == symbol && (e.selectedAsset.Mint == "" || e.selectedAsset.Mint == mint) { e.paperWSArmed = false }
		e.mu.Unlock()
		e.Start()
	}
	return nil
}

func (e *Engine) closeSuperRiskOnOneSecondTrend(tok TokenConfig, candles []Candle, price float64) {
	trend := superRiskOneSecondTrend(candles, nowUnix(), tok.IsForex())
	if trend == "" {
		return
	}
	e.mu.RLock()
	var pos *Position
	for i := range e.positions {
		if e.positions[i].Symbol == tok.Symbol {
			cp := e.positions[i]
			pos = &cp
			break
		}
	}
	e.mu.RUnlock()
	if pos == nil || isManualPosition(*pos) || (pos.NormalizedSide() == SideLong && trend != SideShort) || (pos.NormalizedSide() == SideShort && trend != SideLong) {
		return
	}
	_, _ = e.executeClose(pos.ID, "VIRADA 1s", price)
}

func (e *Engine) selectedPaperLivePrice(tok TokenConfig) float64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.realModeLocked() || e.selectedAsset == nil || e.selectedAsset.Symbol != tok.Symbol || e.selectedAsset.Mint != tok.Mint {
		return 0
	}
	ps := e.pairs[tok.Symbol]
	if ps == nil || ps.LiveTimeframe != "1s WS" || ps.Price <= 0 || ps.LiveTickAt <= 0 || nowUnix()-ps.LiveTickAt > 3 {
		return 0
	}
	return ps.Price
}

func (e *Engine) Reset() {
	e.mu.Lock()
	if e.realModeLocked() {
		e.mu.Unlock()
		return
	}
	e.resetSessionLocked(fmt.Sprintf("Saldo resetado para %s · pronto para simular", formatUSD(e.startingUSD)))
	e.saveStateLocked()
	e.mu.Unlock()
}

func (e *Engine) resetSessionLocked(bannerText string) {
	e.cashUSD = e.startingUSD
	e.positions = nil
	e.trades = nil
	e.feed = nil
	e.counters = Counters{}
	e.cooldownUntil = make(map[string]int64)
	e.sessionStartTS = nowUnix()
	e.cycleCount = 0
	for _, p := range e.pairs {
		p.HasPosition = false
	}
	e.banner = BannerState{
		Kind: "scan",
		Text: bannerText,
		TS:   nowUnix(),
	}
	e.pushFeedLocked("SCAN", "RESET", bannerText, formatUSD(e.startingUSD), "blue")
}

func (e *Engine) RefreshPricesOnly() {
	e.refreshRealBalance(false)
	e.refreshNewsCalendar()
	prices, err := e.market.GetPrices(e.priceTokens())
	if err != nil {
		e.mu.Lock()
		e.lastError = err.Error()
		e.connected = false
		e.mu.Unlock()
		return
	}
	e.mu.Lock()
	e.connected = true
	e.lastError = ""
	for sym, px := range prices {
		if ps, ok := e.pairs[sym]; ok {
			ps.Price = px
		}
	}
	e.updatePositionsMarkLocked(prices)
	e.mu.Unlock()

	if px := prices["XAUUSD"]; px > 0 {
		e.maybeFireNewsHunter(px)
	}
	if e.isRunning() {
		e.checkExits(prices)
	}
	e.enforceProfitTarget()
}

type chartFetchResult struct {
	c1h       []Candle
	c15m      []Candle
	c5m       []Candle
	spreadPct float64
	spreadOK  bool
	haveData  bool
}

func (e *Engine) fetchTokenChartData(tok TokenConfig) chartFetchResult {
	res := chartFetchResult{}
	if tok.IsForex() && tok.Symbol != "XAUUSD" {
		return e.fetchCapitalChart(tok)
	}
	c1h, err1h := e.market.GetCandles(tok.Pool, "1h", 72)
	c15m, err15 := e.market.GetCandles(tok.Pool, "15m", 72)
	var c5m []Candle
	if err1h != nil || err15 != nil || len(c1h) == 0 || len(c15m) == 0 {
		c5m, _ = e.market.GetCandles(tok.Pool, "5m", 72)
	}
	rateLimited := (err1h != nil && strings.Contains(err1h.Error(), "429")) || (err15 != nil && strings.Contains(err15.Error(), "429"))
	if !rateLimited && (err1h != nil || err15 != nil || len(c15m) == 0 || len(c1h) == 0) && tok.Mint != "" && !tok.IsForex() {
		if pool := e.market.ResolveSolanaPool(tok.Mint); pool != "" && pool != tok.Pool {
			c1h, err1h = e.market.GetCandles(pool, "1h", 72)
			c15m, err15 = e.market.GetCandles(pool, "15m", 72)
			c5m, _ = e.market.GetCandles(pool, "5m", 72)
		}
	}

	if err15 != nil || len(c15m) == 0 {
		if len(c5m) >= 12 {
			c15m = resampleCandles(c5m, 900)
		}
	}
	if err1h != nil || len(c1h) == 0 {
		if len(c15m) >= 16 {
			c1h = resampleCandles(c15m, 3600)
		}
	}
	if len(c15m) == 0 || len(c1h) == 0 {
		return res
	}
	res.c1h = c1h
	res.c15m = c15m
	res.c5m = c5m
	res.haveData = true

	if sp, err := e.market.GetRoundTripSpreadPct(tok); err == nil {
		res.spreadPct = sp
		res.spreadOK = true
	}
	return res
}

func (e *Engine) positionInfoLocked(sym string) (hasPos bool, autoPos *Position, unrealizedPct float64, posSide string) {
	for i := range e.positions {
		if e.positions[i].Symbol == sym {
			hasPos = true
			unrealizedPct = e.positions[i].UnrealizedPct
			posSide = e.positions[i].NormalizedSide()
			if !isManualPosition(e.positions[i]) && autoPos == nil {
				p := e.positions[i]
				autoPos = &p
			}
		}
	}
	return hasPos, autoPos, unrealizedPct, posSide
}

func analyzeTokenChart(tok TokenConfig, data chartFetchResult, now int64, prof RiskProfile, hasPos bool, posSide string, unPct float64, heldSec int64) ChartAnalysis {
	if tok.IsForex() {
		side := ""
		if hasPos {
			side = posSide
			if side == "" {
				side = SideLong
			}
		}
		return AnalyzeForexChart(data.c1h, data.c15m, data.c5m, now, data.spreadPct, data.spreadOK, prof, side, unPct, isForexMarketClosed(now), heldSec)
	}
	return AnalyzeChart(data.c1h, data.c15m, data.c5m, now, data.spreadPct, data.spreadOK, prof, hasPos, unPct, heldSec)
}

func (e *Engine) applyAnalysisToPairLocked(sym string, prices map[string]float64, chart []Candle, data chartFetchResult, an ChartAnalysis) {
	ps := e.pairs[sym]
	if ps == nil {
		ps = &PairSnapshot{Symbol: sym, Mint: sym, Group: "forex", AssetClass: AssetClassForex}
		e.pairs[sym] = ps
	}
	if px := prices[sym]; px > 0 {
		ps.Price = px
	} else if len(chart) > 0 {
		ps.Price = chart[len(chart)-1].Close
	}
	if data.spreadOK {
		ps.SpreadPct = data.spreadPct
		ps.SpreadBlocked = !an.SpreadOK
	}
	if len(chart) > 48 {
		ps.Candles = chart[len(chart)-48:]
	} else if len(chart) > 0 || ps.LiveTimeframe != "1s WS" {
		ps.Candles = chart
	}
	if len(ps.Candles) > 0 && ps.Candles[0].Close > 0 && ps.Price > 0 {
		ps.ChangePct = (ps.Price - ps.Candles[0].Close) / ps.Candles[0].Close * 100.0
	}
	ps.Regime = an.Trend1h
	if an.Pattern != "" && an.Pattern != PatternNone {
		ps.Regime = an.Trend1h + " · " + an.Pattern
	}
	ps.RSI = an.RSI15m
	ps.SignalNote = an.Reason
	ps.Readiness = float64(an.Score)
	ps.ForexClosed = an.ForexClosed
	anCopy := an
	ps.Analysis = &anCopy
	ps.UpdatedAt = nowUnix()
}

func (e *Engine) RefreshMarketOnly() {
	e.cycleMu.Lock()
	defer e.cycleMu.Unlock()

	e.maybeRefreshDexRadar(false)
	e.refreshUniverse(false)
	e.refreshNewsCalendar()
	prices, err := e.market.GetPrices(e.priceTokens())
	if err != nil {
		e.mu.Lock()
		e.lastError = err.Error()
		e.connected = false
		e.mu.Unlock()
		return
	}
	e.mu.Lock()
	e.connected = true
	e.lastError = ""
	prof := profileFor(e.profile)
	for sym, px := range prices {
		if ps, ok := e.pairs[sym]; ok {
			ps.Price = px
		}
	}
	e.updatePositionsMarkLocked(prices)
	tokens := e.universeTokensLocked()
	if e.universe == "all" || e.universe == "auto" || e.universe == "forex" {
		seenCap := map[string]bool{}
		for _, tok := range tokens {
			seenCap[tok.Symbol] = true
		}
		for _, spec := range capitalWatchlist {
			if !seenCap[spec.Symbol] {
				tokens = append(tokens, capitalToken(spec))
			}
		}
	}
	e.mu.Unlock()
	now := nowUnix()
	for _, tok := range tokens {
		data := e.fetchTokenChartData(tok)
		if !data.haveData {
			e.mu.Lock()
			if ps := e.pairs[tok.Symbol]; ps != nil {
				ps.ChartError = "sem velas · toque para tentar de novo"
			}
			e.mu.Unlock()
			continue
		}
		e.mu.Lock()
		hasPos, _, unPct, posSide := e.positionInfoLocked(tok.Symbol)
		an := analyzeTokenChart(tok, data, now, prof, hasPos, posSide, unPct, 0)
		e.mu.Unlock()
		an = e.applyBuyPressure(tok, an, prof)
		e.mu.Lock()
		e.applyAnalysisToPairLocked(tok.Symbol, prices, data.c15m, data, an)
		if ps := e.pairs[tok.Symbol]; ps != nil {
			ps.ChartError = ""
		}
		e.mu.Unlock()
	}
	e.rescoreRadarFromPairs()
}

func (e *Engine) RunCycle() {
	e.cycleMu.Lock()
	defer e.cycleMu.Unlock()

	e.setStage("Scout")
	e.maybeRefreshDexRadar(false)
	e.refreshUniverse(false)
	e.refreshNewsCalendar()
	prices, err := e.market.GetPrices(e.priceTokens())
	if err != nil {
		e.mu.Lock()
		e.lastError = err.Error()
		e.connected = false
		e.activeStage = "Idle"
		e.pushFeedLocked("FILTER", "REDE", "Falha ao buscar preços: "+err.Error(), "ERRO", "red")
		e.mu.Unlock()
		return
	}

	e.mu.Lock()
	e.connected = true
	e.lastError = ""
	profID := normalizeProfile(e.profile)
	prof := profileFor(profID)
	newsItems := e.cryptoNewsSnapshot()
	marketHigh, marketWhy := marketRiskHigh(newsItems, time.Now())
	if marketHigh && normalizeNewsMode(e.newsMode) != NewsModeOff && profID == ProfileAggressive {
		profID = ProfileMedium
		prof = profileFor(profID)
	}
	for sym, px := range prices {
		if ps, ok := e.pairs[sym]; ok {
			ps.Price = px
		}
	}
	e.updatePositionsMarkLocked(prices)
	// Build scan list: active universe + any open position symbol not in active universe
	seen := make(map[string]bool)
	scanTokens := make([]TokenConfig, 0, len(AllTokens))
	scanBase := e.universeTokensLocked()
	if e.universe == "auto" {
		scanBase = e.radarTokensLocked()
	}
	// A mint/link added manually is scanned first, independent of selected universe.
	for _, t := range e.watchedTokens {
		if t.Venue == "pump.fun" && !seen[t.Symbol] {
			seen[t.Symbol] = true
			scanTokens = append(scanTokens, t)
		}
	}
	for _, t := range scanBase {
		if !seen[t.Symbol] {
			seen[t.Symbol] = true
			scanTokens = append(scanTokens, t)
		}
	}
	if e.universe == "all" || e.universe == "auto" || e.universe == "forex" {
		for _, spec := range capitalWatchlist {
			if !seen[spec.Symbol] {
				seen[spec.Symbol] = true
				scanTokens = append(scanTokens, capitalToken(spec))
			}
		}
	}
	for _, pos := range e.positions {
		if !seen[pos.Symbol] {
			if tok, ok := e.lookupTokenLocked(pos.Symbol); ok {
				seen[tok.Symbol] = true
				scanTokens = append(scanTokens, tok)
			}
		}
	}
	if e.selectedAsset != nil {
		scanTokens = []TokenConfig{*e.selectedAsset}
	}
	e.mu.Unlock()

	if px := prices["XAUUSD"]; px > 0 {
		e.maybeFireNewsHunter(px)
	}

	// Stage 1: Hard safety exits (SL, Trailing Stop, TP, MaxHold)
	e.setStage("Exit")
	e.checkExits(prices)
	e.enforceProfitTarget()
	e.enforceDailyLossLimit()

	now := nowUnix()
	for _, tok := range scanTokens {
		e.setStage("Filter")
		syntheticManualEntry := false
		e.mu.RLock()
		liveSelectedTarget := e.selectedAsset != nil && e.selectedAsset.Symbol == tok.Symbol && e.selectedAsset.Mint == tok.Mint && prof.ID == ProfileSuperRisk && !e.realModeLocked()
		e.mu.RUnlock()
		var data chartFetchResult
		if liveSelectedTarget && prices[tok.Symbol] > 0 {
			data = chartFetchResult{haveData: true, spreadPct: prof.MaxSpreadPct, spreadOK: true}
			syntheticManualEntry = true
		} else {
			data = e.fetchTokenChartData(tok)
		}
		if !data.haveData {
			e.mu.RLock()
			explicitPump := false
			for _, watched := range e.watchedTokens {
				if watched.Mint == tok.Mint && watched.Venue == "pump.fun" {
					explicitPump = true
					break
				}
			}
			selectedPaperTarget := e.selectedAsset != nil && e.selectedAsset.Symbol == tok.Symbol && e.selectedAsset.Mint == tok.Mint && prof.ID == ProfileSuperRisk && !e.realModeLocked()
			meta := e.dexMeta[tok.Symbol]
			spotPx := prices[tok.Symbol]
			if spotPx <= 0 {
				if ps := e.pairs[tok.Symbol]; ps != nil {
					spotPx = ps.Price
				}
			}
			paperSuperRisk := prof.ID == ProfileSuperRisk && !e.realModeLocked()
			e.mu.RUnlock()
			if (explicitPump || selectedPaperTarget) && paperSuperRisk && spotPx > 0 && meta.RugStatus != "danger" {
				// Explicit targets can be entered from the live quote even before candles exist.
				syntheticManualEntry = true
				data.haveData = true
				data.spreadPct = prof.MaxSpreadPct
				data.spreadOK = true
			}
		}
		if !data.haveData {
			e.mu.Lock()
			if ps := e.pairs[tok.Symbol]; ps != nil {
				ps.ChartError = "sem velas · toque para tentar de novo"
			}
			e.counters.Blocked++
			srcName := "GeckoTerminal"
			if tok.IsForex() {
				srcName = "fonte pública / Capital"
			}
			e.pushFeedLocked("FILTER", displaySymbol(tok.Symbol), "Sem velas "+srcName+" (1h/15m)", "BLOQ", "red")
			e.mu.Unlock()
			continue
		}

		e.setStage("Analyst")
		e.mu.Lock()
		e.counters.Analyzed++
		hasPos, autoPos, unPct, posSide := e.positionInfoLocked(tok.Symbol)
		held := int64(0)
		if autoPos != nil && autoPos.OpenedAt > 0 {
			held = now - autoPos.OpenedAt
		}
		an := analyzeTokenChart(tok, data, now, prof, hasPos, posSide, unPct, held)
		if syntheticManualEntry {
			slPct := prof.SLMinPct
			trailAct, trailDist := prof.TrailActPct, prof.TrailDistPct
			if tok.IsForex() {
				slPct, trailAct, trailDist = prof.ForexSLMinPct, prof.ForexTrailActPct, prof.ForexTrailDistPct
			}
			an = ChartAnalysis{
				Score: 0, Verdict: VerdictBuy, Trend1h: TrendFlat, Structure15m: TrendFlat,
				Pattern: "Entrada manual pelo Radar", SpreadPct: data.spreadPct, SpreadOK: true,
				Reason: "Entrada imediata: ativo selecionado no Radar; stop individual mantido",
				ShouldBuy: true, SLPct: slPct, TPPct: takeProfitPct(slPct, prof),
				TrailActPct: trailAct, TrailDistPct: trailDist, MaxHoldMin: prof.MaxHoldMin,
			}
		}
		e.mu.Unlock()
		an = e.applyBuyPressure(tok, an, prof)
		// Prefer the selected asset's live 1s tape for Super-risk direction and exits.
		if prof.ID == ProfileSuperRisk {
			e.mu.RLock()
			if ps := e.pairs[tok.Symbol]; ps != nil && ps.LiveTimeframe == "1s WS" && len(ps.Candles) > 0 {
				data.c15m = append([]Candle(nil), ps.Candles...)
			}
			e.mu.RUnlock()
		}
		if prof.ID == ProfileSuperRisk && !e.realModeLocked() && !hasPos {
			trend := superRiskOneSecondTrend(data.c15m, now, tok.IsForex())
			an.ShouldBuy = trend == SideLong
			an.ShouldShort = tok.IsForex() && trend == SideShort
			if trend == "" {
				an.Verdict = VerdictWait
				an.Reason = "Super arriscado: aguardando tendência confirmada no WebSocket 1s"
			} else {
				an.Verdict = VerdictWait
				if an.ShouldBuy {
					an.Verdict = VerdictBuy
				} else {
					an.Verdict = VerdictShort
				}
				an.Reason = fmt.Sprintf("Super arriscado · tendência %s confirmada no 1s", strings.ToLower(trend))
			}
		}
		e.mu.Lock()
		e.applyAnalysisToPairLocked(tok.Symbol, prices, data.c15m, data, an)
		if ps := e.pairs[tok.Symbol]; ps != nil {
			ps.ChartError = ""
		}

		openCount := len(e.positions)
		cash := e.cashUSD
		equity := e.equityLocked()
		isRunning := e.running
		cdUntil := e.cooldownUntil[tok.Symbol]
		spotPx := e.pairs[tok.Symbol].Price
		e.mu.Unlock()

		// Chart-based SELL on open automatic positions
		if isRunning && autoPos != nil && an.ShouldSell {
			e.setStage("Exit")
			_, _ = e.executeClose(autoPos.ID, an.SellReason, spotPx)
			continue
		}

		if hasPos {
			e.mu.Lock()
			e.counters.Skipped++
			e.pushFeedLocked("SKIP", "$"+tok.Symbol, fmt.Sprintf("%s · nota %d/100 · %s", an.Verdict, an.Score, an.Reason), "HOLD", "gray")
			e.mu.Unlock()
			continue
		}

		if !an.SpreadOK {
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, an.Reason, "BLOQ", "red")
			e.mu.Unlock()
			continue
		}

		if tok.Venue == "pump.fun" {
			stage := "curve"
			if meta, ok := e.dexMeta[tok.Symbol]; ok && meta.Stage != "" {
				stage = meta.Stage
			}
			if ok, why := pumpProfileAllows(e.profile, stage); !ok {
				e.mu.Lock()
				e.counters.Blocked++
				e.pushFeedLocked("FILTER", "$"+tok.Symbol, why, "BLOQ", "red")
				e.mu.Unlock()
				continue
			}
			cfg := e.pumpSettings()
			if e.realModeLocked() && !cfg.RealEnabled {
				e.mu.Lock()
				e.counters.Blocked++
				e.pushFeedLocked("FILTER", "$"+tok.Symbol, "pump.fun Real desligado", "BLOQ", "red")
				e.mu.Unlock()
				continue
			}
		}
		if !an.ShouldBuy && !an.ShouldShort {
			e.mu.Lock()
			e.counters.Skipped++
			e.pushFeedLocked("SKIP", displaySymbol(tok.Symbol), fmt.Sprintf("Nota %d/100 · %s", an.Score, an.Reason), "SKIP", "gray")
			e.mu.Unlock()
			continue
		}

		if !isRunning {
			continue
		}

		if tok.IsForex() {
			e.mu.Lock()
			blocked, why := e.newsBlocksXAUEntryLocked(profitNow())
			e.mu.Unlock()
			if blocked {
				e.mu.Lock()
				e.counters.Blocked++
				e.pushFeedLocked("FILTER", "XAUUSD", why, "BLOQ", "red")
				e.mu.Unlock()
				continue
			}
		} else {
			e.mu.Lock()
			mode := e.newsModeLocked()
			e.mu.Unlock()
			dec := cryptoEntryDecision(mode, tok.Symbol, newsItems, time.Now(), an.ShouldBuy)
			if dec.Block {
				e.mu.Lock()
				e.counters.Blocked++
				e.pushFeedLocked("FILTER", displaySymbol(tok.Symbol), dec.Reason, "BLOQ", "red")
				e.mu.Unlock()
				continue
			}
			if dec.Boost > 0 {
				an.Score += dec.Boost
				if an.Score > 100 {
					an.Score = 100
				}
				an.Reason = dec.Reason + " · " + an.Reason
			}
		}

		// Cooldown guard after stop-out on same token
		if cdUntil > now {
			remSec := int(cdUntil - now)
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, fmt.Sprintf("Pausa pós-stop ativa (%d s restantes)", remSec), "BLOQ", "red")
			e.mu.Unlock()
			continue
		}
		if prof.ID == ProfileSuperRisk && cdUntil > 0 && !tok.IsForex() {
			liveCandles := data.c15m
			if !hasFreshOneSecondTape(liveCandles, now) {
				e.mu.Lock()
				e.counters.Blocked++
				e.pushFeedLocked("FILTER", "$"+tok.Symbol, "Reentrada aguardando WebSocket 1s atualizado", "BLOQ", "red")
				e.mu.Unlock()
				continue
			}
			if oneSecondSelloff(liveCandles) {
				e.mu.Lock()
				e.counters.Blocked++
				e.pushFeedLocked("FILTER", "$"+tok.Symbol, "Reentrada adiada: queda rápida detectada no 1s", "BLOQ", "red")
				e.mu.Unlock()
				continue
			}
		}

		if venueCrowded(e, tok) {
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", displaySymbol(tok.Symbol), "limite de posições nesta venue", "BLOQ", "red")
			e.mu.Unlock()
			continue
		}
		if openCount >= prof.MaxOpen {
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, fmt.Sprintf("Nota %d/100 · limite de %d posição(ões) aberta(s) (%s)", an.Score, prof.MaxOpen, prof.Label), "BLOQ", "red")
			e.mu.Unlock()
			continue
		}

		if cash < MinOrderUSD+SolanaFeeUSD {
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, "Saldo livre insuficiente", "BLOQ", "red")
			e.mu.Unlock()
			continue
		}

		// Stage 3: Sniper execution based on Chart Analysis (LONG or SHORT for Forex)
		e.setStage("Sniper")
		orderUSD := positionSizeUSD(equity, cash, prof)
		if risk := e.radarRiskLocked(tok.Symbol); risk > 0 {
			orderUSD = sizeForRisk(orderUSD, risk)
		}
		if marketHigh && normalizeNewsMode(e.newsMode) != NewsModeOff {
			orderUSD *= 0.5
		}
		tag := profileTag("Gráfico", profID)
		reason := fmt.Sprintf("Nota %d/100 · %s", an.Score, an.Reason)
		if marketHigh && marketWhy != "" && normalizeNewsMode(e.newsMode) != NewsModeOff {
			reason += " · Risco de mercado alto · " + marketWhy
		}
		entrySide := SideLong
		if an.ShouldShort && tok.IsForex() {
			entrySide = SideShort
		}
		_, _ = e.executeOpen(tok, entrySide, orderUSD, tag, reason, an.SLPct, an.TPPct, an.TrailActPct, an.TrailDistPct, an.MaxHoldMin, spotPx)
	}

	e.mu.Lock()
	e.cycleCount++
	e.lastCycleTS = nowUnix()
	e.activeStage = "Idle"
	if e.running && e.banner.Kind == "scan" {
		if len(e.positions) > 0 {
			e.banner = BannerState{
				Kind: "scan",
				Text: fmt.Sprintf("Exit · monitorando %d posição(ões) no gráfico + SL/trailing ao vivo", len(e.positions)),
				TS:   nowUnix(),
			}
		} else {
			e.banner = BannerState{
				Kind: "scan",
				Text: fmt.Sprintf("Scout · ciclo #%d · analisando %d gráficos (%s)", e.cycleCount, len(scanTokens), prof.Label),
				TS:   nowUnix(),
			}
		}
	}
	e.saveStateLocked()
	e.mu.Unlock()
	e.rescoreRadarFromPairs()
}

func (e *Engine) checkExits(prices map[string]float64) {
	e.mu.RLock()
	positionsCopy := make([]Position, len(e.positions))
	copy(positionsCopy, e.positions)
	e.mu.RUnlock()

	now := nowUnix()
	for _, pos := range positionsCopy {
		px := prices[pos.Symbol]
		if px <= 0 {
			continue
		}
		reason := ""
		if isLiquidated(pos, px) {
			// v3.2: gap além do preço de liquidação -> fecha já, perda limitada à margem isolada
			reason = ExitReasonLiquidation
		} else if pos.NormalizedSide() == SideShort {
			if px >= pos.StopLoss {
				if pos.TrailingActive {
					reason = "TRAILING"
				} else {
					reason = "STOP"
				}
			} else if pos.TakeProfit > 0 && px <= pos.TakeProfit {
				reason = "ALVO"
			} else if pos.MaxHoldMin > 0 && now-pos.OpenedAt >= int64(pos.MaxHoldMin*60) {
				reason = "TEMPO"
			}
		} else {
			if px <= pos.StopLoss {
				if pos.TrailingActive {
					reason = "TRAILING"
				} else {
					reason = "STOP"
				}
			} else if pos.TakeProfit > 0 && px >= pos.TakeProfit {
				reason = "ALVO"
			} else if pos.MaxHoldMin > 0 && now-pos.OpenedAt >= int64(pos.MaxHoldMin*60) {
				reason = "TEMPO"
			}
		}
		if reason == "" {
			e.mu.RLock()
			mode := e.newsModeLocked()
			e.mu.RUnlock()
			dec := cryptoPositionDecision(mode, pos.Symbol, e.cryptoNewsSnapshot(), time.Now())
			if dec.Exit {
				reason = dec.Reason
				e.mu.Lock()
				for i := range e.positions {
					if e.positions[i].ID == pos.ID {
						e.positions[i].NewsImpact = dec.Impact
						e.positions[i].NewsHeadline = dec.Headline
					}
				}
				e.mu.Unlock()
			} else if dec.Tighten {
				e.tightenStopForNews(pos.ID, px, dec)
			}
		}
		if reason != "" {
			_, _ = e.executeClose(pos.ID, reason, px)
		}
	}
}

func (e *Engine) tightenStopForNews(posID string, px float64, dec cryptoNewsDecision) {
	if px <= 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.positions {
		pos := &e.positions[i]
		if pos.ID != posID || pos.StopLoss <= 0 {
			continue
		}
		pos.NewsImpact = dec.Impact
		pos.NewsHeadline = dec.Headline
		if pos.NormalizedSide() == SideShort {
			tight := px + (pos.StopLoss-px)*0.45
			if tight < pos.StopLoss && tight > px {
				pos.StopLoss = tight
			}
		} else {
			tight := px - (px-pos.StopLoss)*0.45
			if tight > pos.StopLoss && tight < px {
				pos.StopLoss = tight
			}
		}
	}
}

// SimBuy: amountUSD <= 0 => tamanho de mão do perfil ativo (% do patrimônio).
func (e *Engine) SimBuy(symbol string, amountUSD float64) (*Position, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	tok, ok := e.lookupToken(symbol)
	if !ok {
		return nil, fmt.Errorf("par desconhecido: %s", symbol)
	}
	e.mu.RLock()
	cash := e.cashUSD
	profID := normalizeProfile(e.profile)
	prof := profileFor(profID)
	if amountUSD <= 0 {
		amountUSD = positionSizeUSD(e.equityLocked(), cash, prof)
	}
	ps := e.pairs[tok.Symbol]
	spot := 0.0
	if ps != nil {
		spot = ps.Price
	}
	slPct := (prof.SLMinPct + prof.SLMaxPct) / 2.0
	trailAct := prof.TrailActPct
	trailDist := prof.TrailDistPct
	maxSp := prof.MaxSpreadPct
	if tok.IsForex() {
		slPct = (prof.ForexSLMinPct + prof.ForexSLMaxPct) / 2.0
		trailAct = prof.ForexTrailActPct
		trailDist = prof.ForexTrailDistPct
		maxSp = prof.ForexMaxSpreadPct
	}
	if ps != nil && ps.Analysis != nil && ps.Analysis.SLPct > 0 {
		slPct = ps.Analysis.SLPct
	}
	e.mu.RUnlock()
	if amountUSD < MinOrderUSD {
		amountUSD = MinOrderUSD
	}

	if cash < amountUSD+SolanaFeeUSD {
		return nil, fmt.Errorf("saldo insuficiente ($%.2f disponível)", cash)
	}
	if spot <= 0 {
		prices, err := e.market.GetPrices([]TokenConfig{tok})
		if err == nil && prices[tok.Symbol] > 0 {
			spot = prices[tok.Symbol]
		}
	}
	if spot <= 0 {
		return nil, fmt.Errorf("sem preço ao vivo para %s", tok.Symbol)
	}

	if sp, sErr := e.market.GetRoundTripSpreadPct(tok); sErr == nil && sp > maxSp {
		msg := fmt.Sprintf("⛔ Compra manual bloqueada: spread %s %.2f%% > %.2f%% (%s)", displaySymbol(tok.Symbol), sp, maxSp, prof.Label)
		e.mu.Lock()
		e.banner = BannerState{Kind: "stop", Text: msg, TS: nowUnix()}
		e.pushFeedLocked("FILTER", "$"+tok.Symbol, msg, "BLOQ", "red")
		e.saveStateLocked()
		e.mu.Unlock()
		return nil, fmt.Errorf("%s", msg)
	}

	strat := profileTag("Manual", profID)
	pos, err := e.executeOpen(tok, SideLong, amountUSD, strat, "Compra manual", slPct, 0, trailAct, trailDist, 48*60, spot)
	e.setStage("Idle")
	return pos, err
}

// SimShort opens a manual SHORT position (Forex/CFD only, e.g. XAUUSD).
func (e *Engine) SimShort(symbol string, amountUSD float64) (*Position, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	tok, ok := findToken(symbol)
	if !ok {
		return nil, fmt.Errorf("par desconhecido: %s", symbol)
	}
	if !tok.IsForex() {
		return nil, fmt.Errorf("SHORT disponível apenas para ativos Forex/CFD (XAUUSD)")
	}
	e.mu.RLock()
	cash := e.cashUSD
	profID := normalizeProfile(e.profile)
	prof := profileFor(profID)
	if amountUSD <= 0 {
		amountUSD = positionSizeUSD(e.equityLocked(), cash, prof)
	}
	ps := e.pairs[tok.Symbol]
	spot := ps.Price
	slPct := (prof.ForexSLMinPct + prof.ForexSLMaxPct) / 2.0
	if ps.Analysis != nil && ps.Analysis.SLPct > 0 {
		slPct = ps.Analysis.SLPct
	}
	e.mu.RUnlock()
	if amountUSD < MinOrderUSD {
		amountUSD = MinOrderUSD
	}
	if cash < amountUSD {
		return nil, fmt.Errorf("saldo insuficiente ($%.2f disponível)", cash)
	}
	if spot <= 0 {
		prices, err := e.market.GetPrices([]TokenConfig{tok})
		if err == nil && prices[tok.Symbol] > 0 {
			spot = prices[tok.Symbol]
		}
	}
	if spot <= 0 {
		return nil, fmt.Errorf("sem preço ao vivo para %s", tok.Symbol)
	}
	if sp, sErr := e.market.GetRoundTripSpreadPct(tok); sErr == nil && sp >= xauMaxSpreadPct {
		msg := fmt.Sprintf("⛔ Short manual bloqueado: spread %s %.2f%% > %.2f%% (%s)", tok.Symbol, sp, prof.ForexMaxSpreadPct, prof.Label)
		e.mu.Lock()
		e.banner = BannerState{Kind: "stop", Text: msg, TS: nowUnix()}
		e.pushFeedLocked("FILTER", tok.Symbol, msg, "BLOQ", "red")
		e.saveStateLocked()
		e.mu.Unlock()
		return nil, fmt.Errorf("%s", msg)
	}
	strat := profileTag("Manual", profID)
	pos, err := e.executeOpen(tok, SideShort, amountUSD, strat, "Venda (Short) manual", slPct, 0, prof.ForexTrailActPct, prof.ForexTrailDistPct, 48*60, spot)
	e.setStage("Idle")
	return pos, err
}

func (e *Engine) executeBuy(tok TokenConfig, amountUSD float64, strategy, reason string, slPct, tpPct, trailAct, trailDist float64, maxHoldMin int, fallbackSpot float64) (*Position, error) {
	return e.executeOpen(tok, SideLong, amountUSD, strategy, reason, slPct, tpPct, trailAct, trailDist, maxHoldMin, fallbackSpot)
}

func (e *Engine) executeOpen(tok TokenConfig, side string, amountUSD float64, strategy, reason string, slPct, tpPct, trailAct, trailDist float64, maxHoldMin int, fallbackSpot float64) (*Position, error) {
	e.mu.Lock()
	e.refreshProfitDayLocked(profitNow())
	locked := e.profitLockedLocked(profitNow())
	trailBlock := e.profitSmart && e.profitTrailDay == localDayKey(profitNow()) && e.profitResumeDay != localDayKey(profitNow())
	e.mu.Unlock()
	if locked || trailBlock {
		return nil, fmt.Errorf("meta diária batida · novas entradas bloqueadas até amanhã ou Retomar hoje")
	}
	if tok.IsForex() {
		e.mu.Lock()
		blocked, why := e.newsBlocksXAUEntryLocked(profitNow())
		bypass := e.newsHunterBypass
		e.mu.Unlock()
		if blocked && !bypass {
			return nil, fmt.Errorf("%s", why)
		}
	}
	if side != SideShort {
		side = SideLong
	}
	if !tok.IsForex() {
		side = SideLong
	}
	e.mu.RLock()
	realMeme := e.realModeLocked() && !tok.IsForex()
	e.mu.RUnlock()
	if realMeme {
		return e.phantomOpen(tok, strategy, reason, slPct, tpPct, trailAct, trailDist, maxHoldMin, fallbackSpot)
	}
	var q QuoteResult
	liveSpot := e.selectedPaperLivePrice(tok)
	e.mu.RLock()
	requiresLiveMemeFeed := !realMeme && tok.Mint != "" && normalizeProfile(e.profile) == ProfileSuperRisk
	e.mu.RUnlock()
	if requiresLiveMemeFeed && liveSpot <= 0 {
		return nil, fmt.Errorf("WS 1s disconnected for $%s; entry blocked until live price arrives", tok.Symbol)
	}
	if liveSpot > 0 {
		q = QuoteResult{Price: liveSpot, Route: "WebSocket 1s (PAPER)"}
	} else if side == SideShort {
		q = e.market.GetSellQuote(tok, 1.0, fallbackSpot)
	} else {
		q = e.market.GetBuyQuote(tok, amountUSD, fallbackSpot)
	}
	if q.Price <= 0 {
		return nil, fmt.Errorf("cotação inválida para %s", tok.Symbol)
	}

	e.mu.RLock()
	prof := profileFor(e.profile)
	e.mu.RUnlock()

	leverage := 1.0
	entryFee := SolanaFeeUSD
	assetClass := AssetClassSolana
	if tok.IsForex() {
		e.mu.RLock()
		if tok.Symbol == "XAUUSD" {
			leverage = effectiveForexLeverage(e.forexLeverage, prof)
		} else {
			leverage = effectiveForexLeverage(0, prof)
		}
		accountLev := e.capitalLeverage
		realCap := e.realModeLocked() && e.capitalExecutesLocked()
		e.mu.RUnlock()
		if realCap {
			leverage = brazilLeverageCap(capitalKind(tok.Symbol), accountLev, leverage)
		}
		slPct = clampForexSLPct(slPct, leverage)
		entryFee = 0.0
		assetClass = AssetClassForex
	} else {
		leverage = 1
	}
	notionalUSD := amountUSD * leverage
	qty := notionalUSD / q.Price

	var sl, tp float64
	if side == SideShort {
		sl = q.Price * (1.0 + slPct/100.0)
		if tpPct > 0 {
			tp = q.Price * (1.0 - tpPct/100.0)
		}
	} else {
		sl = q.Price * (1.0 - slPct/100.0)
		if tpPct > 0 {
			tp = q.Price * (1.0 + tpPct/100.0)
		}
	}

	pos := Position{
		ID:             e.nextID("pos"),
		Symbol:         tok.Symbol,
		Mint:           tok.Mint,
		Decimals:       tok.Decimals,
		Side:           side,
		AssetClass:     assetClass,
		Leverage:       leverage,
		NotionalUSD:    notionalUSD,
		Qty:            qty,
		EntryPrice:     q.Price,
		CurrentPrice:   q.Price,
		PeakPrice:      q.Price,
		TroughPrice:    q.Price,
		CostUSD:        amountUSD,
		StopLoss:       sl,
		TakeProfit:     tp,
		TrailActPct:    trailAct,
		TrailDistPct:   trailDist,
		TrailingActive: false,
		MaxHoldMin:     maxHoldMin,
		OpenedAt:       nowUnix(),
		Strategy:       strategy,
		Route:          q.Route,
		Reason:         reason,
		UnrealizedUSD:  0,
		UnrealizedPct:  0,
		Epic:           tok.Epic,
		Venue:          tok.Venue,
	}
	if pos.Venue == "" {
		if tok.IsForex() {
			pos.Venue = "capital"
		} else {
			pos.Venue = "dex"
		}
	}
	if risk := e.radarRiskLocked(tok.Symbol); risk > 0 {
		pos.RiskLevel = riskLevelOf(risk)
	}
	if pos.IsForex() {
		pos.LiqPrice = pos.liqPrice()
	}
	if !pos.IsForex() {
		if hit, ok := strongestNews(recentNewsFor(e.cryptoNewsSnapshot(), tok.Symbol, time.Now())); ok {
			pos.NewsImpact = hit.Impact
			pos.NewsHeadline = hit.Title
		}
	}
	if ps, ok := e.pairs[tok.Symbol]; ok {
		pos.EntrySnap = snapshotFromPair(ps, q.Price)
	}

	e.mu.Lock()
	if e.cashUSD < amountUSD+entryFee {
		e.mu.Unlock()
		return nil, fmt.Errorf("saldo insuficiente")
	}
	e.cashUSD -= (amountUSD + entryFee)
	e.positions = append(e.positions, pos)
	delete(e.cooldownUntil, tok.Symbol)
	e.counters.Trades++
	if ps, ok := e.pairs[tok.Symbol]; ok {
		ps.HasPosition = true
		ps.PositionSide = side
		ps.Price = q.Price
	}
	badge := "BUY"
	tone := "green"
	verb := "COMPRA"
	if side == SideShort {
		badge = "SHORT"
		tone = "red"
		verb = "SHORT"
	}
	levTag := ""
	if leverage > 1.0 {
		levTag = fmt.Sprintf(" (%.0fx)", leverage)
	}
	e.banner = BannerState{
		Kind: "buy",
		Text: fmt.Sprintf("✔ %s %s%s · $%.2f · %s · %s", verb, displaySymbol(tok.Symbol), levTag, amountUSD, strategy, reason),
		TS:   nowUnix(),
	}
	e.pushFeedLocked(badge, displaySymbol(tok.Symbol), fmt.Sprintf("%s%s · %s", reason, levTag, q.Route), fmt.Sprintf("$%.2f", amountUSD), tone)
	e.saveStateLocked()
	e.mu.Unlock()
	if tok.IsForex() {
		e.mu.RLock()
		useCapital := e.capitalExecutesLocked()
		e.mu.RUnlock()
		if useCapital {
			e.mirrorCapitalOpen(pos)
		}
	}
	return &pos, nil
}

func (e *Engine) SimClose(posID string) (*TradeRecord, error) {
	e.mu.RLock()
	var target *Position
	for i := range e.positions {
		if e.positions[i].ID == posID || (posID == "" && i == 0) {
			p := e.positions[i]
			target = &p
			break
		}
	}
	e.mu.RUnlock()
	if target == nil {
		return nil, fmt.Errorf("posição não encontrada")
	}

	spot := target.CurrentPrice
	if tok, ok := e.lookupToken(target.Symbol); ok {
		prices, err := e.market.GetPrices([]TokenConfig{tok})
		if err == nil && prices[target.Symbol] > 0 {
			spot = prices[target.Symbol]
		}
	}

	e.setStage("Exit")
	tr, err := e.executeClose(target.ID, "MANUAL", spot)
	e.setStage("Idle")
	return tr, err
}

func (e *Engine) executeClose(posID, exitReason string, fallbackSpot float64) (*TradeRecord, error) {
	e.mu.RLock()
	var pos *Position
	for i := range e.positions {
		if e.positions[i].ID == posID {
			p := e.positions[i]
			pos = &p
			break
		}
	}
	e.mu.RUnlock()
	if pos == nil {
		return nil, fmt.Errorf("posição já encerrada")
	}
	e.mu.RLock()
	realMeme := e.realModeLocked() && !pos.IsForex() && strings.HasPrefix(pos.Route, "Phantom")
	e.mu.RUnlock()
	if realMeme {
		return e.phantomClose(*pos, exitReason, fallbackSpot)
	}

	tok, _ := e.lookupToken(pos.Symbol)
	var q QuoteResult
	if liveSpot := e.selectedPaperLivePrice(tok); !realMeme && liveSpot > 0 {
		q = QuoteResult{Price: liveSpot, Route: "WebSocket 1s (PAPER)"}
	} else if pos.NormalizedSide() == SideShort {
		q = e.market.GetBuyQuote(tok, pos.CostUSD, fallbackSpot)
	} else {
		q = e.market.GetSellQuote(tok, pos.Qty, fallbackSpot)
	}
	exitPx := q.Price
	if exitPx <= 0 {
		exitPx = fallbackSpot
	}
	var netProceeds, pnlUSD, feeUSD float64
	tradeSide := "SELL"
	if pos.IsForex() {
		feeUSD = 0
		if pos.NormalizedSide() == SideShort {
			tradeSide = SideShort
			pnlUSD = (pos.EntryPrice - exitPx) * pos.Qty
		} else {
			tradeSide = SideLong
			pnlUSD = (exitPx - pos.EntryPrice) * pos.Qty
		}
		if exitReason == ExitReasonLiquidation || pnlUSD < -pos.CostUSD {
			// v3.2: margem isolada — a perda nunca passa da margem da posição (não drena o caixa restante)
			pnlUSD = -pos.CostUSD
		}
		netProceeds = math.Max(0, pos.CostUSD+pnlUSD)
	} else if pos.Leverage > 1.0 {
		feeUSD = SolanaFeeUSD
		pnlUSD = leveragedMarginPnL(*pos, exitPx)
		if exitReason == ExitReasonLiquidation || pnlUSD < -pos.CostUSD {
			pnlUSD = -pos.CostUSD
		}
		netProceeds = math.Max(0, pos.CostUSD+pnlUSD-SolanaFeeUSD)
	} else {
		grossProceeds := pos.Qty * exitPx
		netProceeds = math.Max(0, grossProceeds-SolanaFeeUSD)
		pnlUSD = netProceeds - pos.CostUSD - SolanaFeeUSD
		feeUSD = SolanaFeeUSD * 2
	}
	pnlPct := 0.0
	if pos.CostUSD > 0 {
		pnlPct = (pnlUSD / pos.CostUSD) * 100.0
	}

	tr := TradeRecord{
		ID:          e.nextID("tr"),
		Symbol:      pos.Symbol,
		Side:        tradeSide,
		AssetClass:  pos.AssetClass,
		Leverage:    pos.Leverage,
		Strategy:    pos.Strategy,
		EntryPrice:  pos.EntryPrice,
		ExitPrice:   exitPx,
		CostUSD:     pos.CostUSD,
		ProceedsUSD: netProceeds,
		PnLUSD:      pnlUSD,
		PnLPct:      pnlPct,
		FeeUSD:      feeUSD,
		ExitReason:  exitReason,
		Route:       q.Route,
		OpenedAt:    pos.OpenedAt,
		ClosedAt:    nowUnix(),
	}

	e.mu.Lock()
	idx := -1
	for i := range e.positions {
		if e.positions[i].ID == posID {
			idx = i
			break
		}
	}
	if idx < 0 {
		e.mu.Unlock()
		return nil, fmt.Errorf("posição já encerrada")
	}
	e.positions = append(e.positions[:idx], e.positions[idx+1:]...)
	e.cashUSD += netProceeds
	e.trades = append([]TradeRecord{tr}, e.trades...)
	if len(e.trades) > 100 {
		e.trades = e.trades[:100]
	}
	e.appendJournalLocked(tr, *pos)
	if ps, ok := e.pairs[pos.Symbol]; ok {
		ps.HasPosition = e.hasPositionLocked(pos.Symbol)
		ps.PositionSide = ""
	}

	// Apply cooldown on same token after stop-out or structure-break loss
	if !isManualPosition(*pos) && (exitReason == "STOP" || exitReason == SellReasonBreakdown || exitReason == ExitReasonLiquidation) {
		if e.cooldownUntil == nil {
			e.cooldownUntil = make(map[string]int64)
		}
		cooldownSec := int64(profileFor(e.profile).CooldownMin * 60)
		if normalizeProfile(e.profile) == ProfileSuperRisk {
			cooldownSec = 15
		}
		if cooldownSec > 0 {
			e.cooldownUntil[pos.Symbol] = nowUnix() + cooldownSec
		}
	}

	sign := "+"
	tone := "green"
	badge := "SELL"
	kind := "sell"
	if pnlUSD < 0 {
		sign = ""
		tone = "red"
		if exitReason == "STOP" || exitReason == SellReasonBreakdown || exitReason == ExitReasonLiquidation {
			badge = "STOP"
			kind = "stop"
		}
	}
	pnlStr := fmt.Sprintf("%s$%.2f", sign, pnlUSD)
	if pnlUSD < 0 {
		pnlStr = fmt.Sprintf("-$%.2f", -pnlUSD)
	}
	e.banner = BannerState{
		Kind: kind,
		Text: fmt.Sprintf("%s $%s · %s (%+.2f%%) · %s", exitReason, pos.Symbol, pnlStr, pnlPct, q.Route),
		TS:   nowUnix(),
	}
	e.pushFeedLocked(badge, "$"+pos.Symbol, fmt.Sprintf("%s · %s (%+.2f%%)", exitReason, q.Route, pnlPct), pnlStr, tone)
	e.saveStateLocked()
	e.mu.Unlock()
	if pos.IsForex() {
		e.mu.RLock()
		useCapital := e.capitalExecutesLocked()
		e.mu.RUnlock()
		if useCapital {
			e.mirrorCapitalCloseEpic(pos.Epic)
		}
	}
	return &tr, nil
}

func (e *Engine) SetProfile(profile string) error {
	if !validProfile(profile) {
		return fmt.Errorf("perfil inválido: %s", profile)
	}
	e.mu.Lock()
	if profile == ProfileSuperRisk && e.realModeLocked() {
		e.mu.Unlock()
		return fmt.Errorf("Super arriscado disponível somente na simulação")
	}
	e.profile = profile
	p := profileFor(profile)
	e.banner = BannerState{
		Kind: "scan",
		Text: "Perfil: " + p.summary(),
		TS:   nowUnix(),
	}
	e.pushFeedLocked("SCAN", "PERFIL", p.summary(), p.Abbr, "blue")
	e.saveStateLocked()
	e.mu.Unlock()
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
	return nil
}

func (e *Engine) equityLocked() float64 {
	eq := e.cashUSD
	for _, pos := range e.positions {
		px := pos.CurrentPrice
		if px <= 0 {
			px = pos.EntryPrice
		}
		if pos.IsForex() || pos.Leverage > 1.0 {
			eq += math.Max(0, pos.CostUSD+leveragedMarginPnL(pos, px))
		} else {
			eq += pos.Qty * px
		}
	}
	return eq
}

func (e *Engine) hasPositionLocked(sym string) bool {
	for _, pos := range e.positions {
		if pos.Symbol == sym {
			return true
		}
	}
	return false
}

func (e *Engine) updatePositionsMarkLocked(prices map[string]float64) {
	for i := range e.positions {
		pos := &e.positions[i]
		px := prices[pos.Symbol]
		if px <= 0 {
			continue
		}
		pos.CurrentPrice = px
		if pos.IsForex() {
			pos.LiqPrice = pos.liqPrice()
		} else {
			pos.LiqPrice = 0
		}
		if pos.NormalizedSide() == SideShort {
			if pos.PeakPrice <= 0 || px < pos.PeakPrice {
				pos.PeakPrice = px
			}
			if pos.TroughPrice <= 0 || px > pos.TroughPrice {
				pos.TroughPrice = px
			}
			if pos.TrailActPct > 0 && pos.TrailDistPct > 0 {
				if pos.PeakPrice <= pos.EntryPrice*(1.0-pos.TrailActPct/100.0) {
					pos.TrailingActive = true
					trailSL := pos.PeakPrice * (1.0 + pos.TrailDistPct/100.0)
					if pos.StopLoss <= 0 || trailSL < pos.StopLoss {
						pos.StopLoss = trailSL
					}
				}
			}
			pos.UnrealizedUSD = (pos.EntryPrice - px) * pos.Qty
		} else {
			if px > pos.PeakPrice {
				pos.PeakPrice = px
			}
			if pos.TroughPrice <= 0 || px < pos.TroughPrice {
				pos.TroughPrice = px
			}
			if pos.TrailActPct > 0 && pos.TrailDistPct > 0 {
				if pos.PeakPrice >= pos.EntryPrice*(1.0+pos.TrailActPct/100.0) {
					pos.TrailingActive = true
					trailSL := pos.PeakPrice * (1.0 - pos.TrailDistPct/100.0)
					if trailSL > pos.StopLoss {
						pos.StopLoss = trailSL
					}
				}
			}
			if pos.IsForex() || pos.Leverage > 1.0 {
				pos.UnrealizedUSD = leveragedMarginPnL(*pos, px)
			} else {
				val := pos.Qty * px
				pos.UnrealizedUSD = val - pos.CostUSD - SolanaFeeUSD*2
			}
		}
		if pos.CostUSD > 0 {
			pos.UnrealizedPct = (pos.UnrealizedUSD / pos.CostUSD) * 100.0
		}
		support, resistance, pattern := 0.0, 0.0, ""
		if ps := e.pairs[pos.Symbol]; ps != nil && ps.Analysis != nil {
			support = ps.Analysis.Support
			resistance = ps.Analysis.Resistance
			pattern = ps.Analysis.Pattern
		}
		if msg := applyProfitLock(pos, pattern, support, resistance); msg != "" {
			e.pushFeedLocked("LOCK", displaySymbol(pos.Symbol), msg, "SL", "green")
		}
	}
}

func (e *Engine) Status() StatusResponse {
	e.mu.RLock()
	defer e.mu.RUnlock()

	tokens := e.universeTokensLocked()
	// A selected Radar asset may be filtered out of the active scan universe,
	// but its snapshot must still be sent so the chart follows that selection.
	if e.selectedAsset != nil {
		tokens = appendToken(tokens, *e.selectedAsset)
	}
	pairs := make([]PairSnapshot, 0, len(tokens))
	for _, t := range tokens {
		if ps, ok := e.pairs[t.Symbol]; ok {
			cp := *ps
			cp.HasPosition = e.hasPositionLocked(t.Symbol)
			if cp.DexURL == "" && t.Pool != "" && !t.IsForex() {
				cp.DexURL = "https://dexscreener.com/solana/" + t.Pool
			}
			if cp.GmgnURL == "" && t.Mint != "" && !t.IsForex() {
				cp.GmgnURL = "https://gmgn.ai/sol/token/" + t.Mint
			}
			if cp.Pool == "" {
				cp.Pool = t.Pool
			}
			pairs = append(pairs, cp)
		}
	}
	posCopy := make([]Position, len(e.positions))
	copy(posCopy, e.positions)
	tradesCopy := make([]TradeRecord, len(e.trades))
	copy(tradesCopy, e.trades)
	feedCopy := make([]FeedEvent, len(e.feed))
	copy(feedCopy, e.feed)

	eq := e.equityLocked()
	pnl := eq - e.startingUSD
	mult := 1.0
	if e.startingUSD > 0 {
		mult = eq / e.startingUSD
	}

	st := StatusResponse{
		Running:          e.running,
		Universe:         e.universe,
		Mode:             ChartMode,
		Profile:          normalizeProfile(e.profile),
		SolGateOK:        e.solGateOK,
		SolGateNote:      e.solGateNote,
		ForexClosed:      isForexMarketClosed(nowUnix()),
		MT5BridgeURL:     e.mt5BridgeURL(),
		ForexLeverage:    normalizeForexLeverageSetting(e.forexLeverage),
		ForexLeverageEff: e.effectiveForexLeverageLocked(),
		CashUSD:          e.cashUSD,
		EquityUSD:        eq,
		StartingUSD:      e.startingUSD,
		TotalPnLUSD:      pnl,
		Multiple:         mult,
		SessionStartTS:   e.sessionStartTS,
		ServerTimeTS:     nowUnix(),
		LastCycleTS:      e.lastCycleTS,
		CycleCount:       e.cycleCount,
		ActiveStage:      e.activeStage,
		Connected:        e.connected,
		LastError:        e.lastError,
		Banner:           e.banner,
		Counters:         e.counters,
		Pairs:            pairs,
		Positions:        posCopy,
		Trades:           tradesCopy,
		Feed:             feedCopy,
		MEXC:             e.mexcStatusLocked(),
		Capital:          e.capitalStatusLocked(),
		DexRadar:         e.dexRadar,
		Radar:            append([]RadarRow(nil), e.radar...),
		SelectedAsset:    e.selectedAsset,
	}
	st.DailyProfitTargetUSD, st.DailyPnLUSD, st.ProfitLocked = e.profitStatusLocked()
	st.DailyProfitSmartTrailing = e.profitSmart
	st.DailyProfitPeakUSD = e.profitPeakUSD
	st.ProfitTrailing = e.profitTrailDay == localDayKey(profitNow()) && !st.ProfitLocked
	st.ProfitFloorUSD = e.profitFloorUSD
	st.ProfitResumedToday = e.profitResumeDay == localDayKey(profitNow())
	st.TradeMode = normalizeTradeMode(e.tradeMode)
	st.RealEquityUSD = e.realEquityUSD
	st.RealStartingUSD = e.realStartUSD
	st.RealPnLUSD = e.realPnLLocked()
	st.News = e.newsStatusLocked(profitNow())
	return st
}

func validMode(m string) bool {
	return m == ChartMode || m == "dual" || m == "meme_sniper" || m == "bounce" || m == "fast"
}

func migrateMode(m string) string {
	return ChartMode
}

func (e *Engine) FlushState() {
	e.mu.Lock()
	e.saveStateLocked()
	e.mu.Unlock()
}
