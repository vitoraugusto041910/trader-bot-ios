package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Engine struct {
	mu             sync.RWMutex
	market         *MarketClient
	statePath      string
	running        bool
	universe       string // "memecoins", "majors", "all"
	mode           string // "chart" (v3.0 Análise Gráfica)
	profile        string // "conservative", "medium", "aggressive"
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
			Text: "Análise Gráfica v3.0 · pronto · clique em Iniciar bot para operar",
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
			Regime:     "Carregando",
			SignalNote: "buscando velas 1h/15m/5m...",
			Readiness:  0,
		}
	}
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
	if validSavedStartingUSD(ps.StartingUSD) {
		e.startingUSD = ps.StartingUSD
	}
	if ps.CashUSD >= 0 {
		e.cashUSD = ps.CashUSD
	}
	if ps.Universe == "memecoins" || ps.Universe == "majors" || ps.Universe == "all" {
		e.universe = ps.Universe
	}
	// v3.0: migrate any legacy mode/strategy cleanly to unified Chart Analysis mode
	e.mode = ChartMode
	e.profile = normalizeProfile(ps.Profile)
	if ps.Version < 2 {
		e.universe = "all"
	}
	e.positions = ps.Positions
	e.trades = ps.Trades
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
}

func (e *Engine) saveStateLocked() {
	ps := PersistedState{
		CashUSD:        e.cashUSD,
		StartingUSD:    e.startingUSD,
		Universe:       e.universe,
		Mode:           ChartMode,
		Profile:        normalizeProfile(e.profile),
		Positions:      e.positions,
		Trades:         e.trades,
		Feed:           e.feed,
		Counters:       e.counters,
		Banner:         e.banner,
		CooldownUntil:  e.cooldownUntil,
		SessionStartTS: e.sessionStartTS,
		Version:        StateVersion,
	}
	data, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return
	}
	tmp := e.statePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err == nil {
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
	if univ != "memecoins" && univ != "majors" && univ != "all" {
		return fmt.Errorf("universo inválido: %s", univ)
	}
	e.mu.Lock()
	e.universe = univ
	label := "Memecoins (6)"
	if univ == "majors" {
		label = "Majors (4)"
	} else if univ == "all" {
		label = "Todos (9)"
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

func (e *Engine) Reset() {
	e.mu.Lock()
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
	prices, err := e.market.GetPrices(AllTokens)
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

	if e.isRunning() {
		e.checkExits(prices)
	}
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
	c1h, err1h := e.market.GetCandles(tok.Pool, "1h", 72)
	c15m, err15 := e.market.GetCandles(tok.Pool, "15m", 72)
	c5m, _ := e.market.GetCandles(tok.Pool, "5m", 72)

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

func (e *Engine) positionInfoLocked(sym string) (hasPos bool, autoPos *Position, unrealizedPct float64) {
	for i := range e.positions {
		if e.positions[i].Symbol == sym {
			hasPos = true
			unrealizedPct = e.positions[i].UnrealizedPct
			if !isManualPosition(e.positions[i]) && autoPos == nil {
				p := e.positions[i]
				autoPos = &p
			}
		}
	}
	return hasPos, autoPos, unrealizedPct
}

func (e *Engine) applyAnalysisToPairLocked(sym string, prices map[string]float64, chart []Candle, data chartFetchResult, an ChartAnalysis) {
	ps := e.pairs[sym]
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
	} else {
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
	anCopy := an
	ps.Analysis = &anCopy
	ps.UpdatedAt = nowUnix()
}

func (e *Engine) RefreshMarketOnly() {
	e.cycleMu.Lock()
	defer e.cycleMu.Unlock()

	prices, err := e.market.GetPrices(AllTokens)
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
	univ := e.universe
	prof := profileFor(e.profile)
	for sym, px := range prices {
		if ps, ok := e.pairs[sym]; ok {
			ps.Price = px
		}
	}
	e.updatePositionsMarkLocked(prices)
	e.mu.Unlock()

	tokens := tokensForUniverse(univ)
	now := nowUnix()
	for _, tok := range tokens {
		data := e.fetchTokenChartData(tok)
		if !data.haveData {
			continue
		}
		e.mu.Lock()
		hasPos, _, unPct := e.positionInfoLocked(tok.Symbol)
		an := AnalyzeChart(data.c1h, data.c15m, data.c5m, now, data.spreadPct, data.spreadOK, prof, hasPos, unPct)
		e.applyAnalysisToPairLocked(tok.Symbol, prices, data.c15m, data, an)
		e.mu.Unlock()
	}
}

func (e *Engine) RunCycle() {
	e.cycleMu.Lock()
	defer e.cycleMu.Unlock()

	e.setStage("Scout")
	prices, err := e.market.GetPrices(AllTokens)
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
	univ := e.universe
	profID := normalizeProfile(e.profile)
	prof := profileFor(profID)
	for sym, px := range prices {
		if ps, ok := e.pairs[sym]; ok {
			ps.Price = px
		}
	}
	e.updatePositionsMarkLocked(prices)
	// Build scan list: active universe + any open position symbol not in active universe
	seen := make(map[string]bool)
	scanTokens := make([]TokenConfig, 0, len(AllTokens))
	for _, t := range tokensForUniverse(univ) {
		seen[t.Symbol] = true
		scanTokens = append(scanTokens, t)
	}
	for _, pos := range e.positions {
		if !seen[pos.Symbol] {
			if tok, ok := findToken(pos.Symbol); ok {
				seen[tok.Symbol] = true
				scanTokens = append(scanTokens, tok)
			}
		}
	}
	e.mu.Unlock()

	// Stage 1: Hard safety exits (SL, Trailing Stop, TP, MaxHold)
	e.setStage("Exit")
	e.checkExits(prices)

	now := nowUnix()
	for _, tok := range scanTokens {
		e.setStage("Filter")
		data := e.fetchTokenChartData(tok)
		if !data.haveData {
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, "Sem velas GeckoTerminal (1h/15m)", "BLOQ", "red")
			e.mu.Unlock()
			continue
		}

		e.setStage("Analyst")
		e.mu.Lock()
		e.counters.Analyzed++
		hasPos, autoPos, unPct := e.positionInfoLocked(tok.Symbol)
		an := AnalyzeChart(data.c1h, data.c15m, data.c5m, now, data.spreadPct, data.spreadOK, prof, hasPos, unPct)
		e.applyAnalysisToPairLocked(tok.Symbol, prices, data.c15m, data, an)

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

		if !an.ShouldBuy {
			e.mu.Lock()
			e.counters.Skipped++
			e.pushFeedLocked("SKIP", "$"+tok.Symbol, fmt.Sprintf("Nota %d/100 · %s", an.Score, an.Reason), "SKIP", "gray")
			e.mu.Unlock()
			continue
		}

		if !isRunning {
			continue
		}

		// Cooldown guard after stop-out on same token
		if cdUntil > now {
			remMin := int((cdUntil-now+59)/60)
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, fmt.Sprintf("Cooldown pós-stop ativo (%d min restantes)", remMin), "BLOQ", "red")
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

		// Stage 3: Sniper execution based on Chart Analysis
		e.setStage("Sniper")
		orderUSD := positionSizeUSD(equity, cash, prof)
		tag := profileTag("Gráfico", profID)
		reason := fmt.Sprintf("Nota %d/100 · %s", an.Score, an.Reason)
		_, _ = e.executeBuy(tok, orderUSD, tag, reason, an.SLPct, an.TPPct, an.TrailActPct, an.TrailDistPct, an.MaxHoldMin, spotPx)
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
		if reason != "" {
			_, _ = e.executeClose(pos.ID, reason, px)
		}
	}
}

// SimBuy: amountUSD <= 0 => tamanho de mão do perfil ativo (% do patrimônio).
func (e *Engine) SimBuy(symbol string, amountUSD float64) (*Position, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	tok, ok := findToken(symbol)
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
	spot := ps.Price
	slPct := (prof.SLMinPct + prof.SLMaxPct) / 2.0
	if ps.Analysis != nil && ps.Analysis.SLPct > 0 {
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

	if sp, sErr := e.market.GetRoundTripSpreadPct(tok); sErr == nil && sp > prof.MaxSpreadPct {
		msg := fmt.Sprintf("⛔ Compra manual bloqueada: spread $%s %.2f%% > %.2f%% (%s)", tok.Symbol, sp, prof.MaxSpreadPct, prof.Label)
		e.mu.Lock()
		e.banner = BannerState{Kind: "stop", Text: msg, TS: nowUnix()}
		e.pushFeedLocked("FILTER", "$"+tok.Symbol, msg, "BLOQ", "red")
		e.saveStateLocked()
		e.mu.Unlock()
		return nil, fmt.Errorf("%s", msg)
	}

	strat := profileTag("Manual", profID)
	pos, err := e.executeBuy(tok, amountUSD, strat, "Compra manual", slPct, 0, prof.TrailActPct, prof.TrailDistPct, 48*60, spot)
	e.setStage("Idle")
	return pos, err
}

func (e *Engine) executeBuy(tok TokenConfig, amountUSD float64, strategy, reason string, slPct, tpPct, trailAct, trailDist float64, maxHoldMin int, fallbackSpot float64) (*Position, error) {
	q := e.market.GetBuyQuote(tok, amountUSD, fallbackSpot)
	if q.Price <= 0 {
		return nil, fmt.Errorf("cotação inválida para %s", tok.Symbol)
	}
	qty := amountUSD / q.Price
	tp := 0.0
	if tpPct > 0 {
		tp = q.Price * (1.0 + tpPct/100.0)
	}
	pos := Position{
		ID:             e.nextID("pos"),
		Symbol:         tok.Symbol,
		Mint:           tok.Mint,
		Decimals:       tok.Decimals,
		Qty:            qty,
		EntryPrice:     q.Price,
		CurrentPrice:   q.Price,
		PeakPrice:      q.Price,
		CostUSD:        amountUSD,
		StopLoss:       q.Price * (1.0 - slPct/100.0),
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
	}

	e.mu.Lock()
	if e.cashUSD < amountUSD+SolanaFeeUSD {
		e.mu.Unlock()
		return nil, fmt.Errorf("saldo insuficiente")
	}
	e.cashUSD -= (amountUSD + SolanaFeeUSD)
	e.positions = append(e.positions, pos)
	e.counters.Trades++
	if ps, ok := e.pairs[tok.Symbol]; ok {
		ps.HasPosition = true
		ps.Price = q.Price
	}
	e.banner = BannerState{
		Kind: "buy",
		Text: fmt.Sprintf("✔ COMPRA $%s · $%.2f · %s · %s", tok.Symbol, amountUSD, strategy, reason),
		TS:   nowUnix(),
	}
	e.pushFeedLocked("BUY", "$"+tok.Symbol, fmt.Sprintf("%s · %s", reason, q.Route), fmt.Sprintf("$%.2f", amountUSD), "green")
	e.saveStateLocked()
	e.mu.Unlock()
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
	if tok, ok := findToken(target.Symbol); ok {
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

	tok, _ := findToken(pos.Symbol)
	q := e.market.GetSellQuote(tok, pos.Qty, fallbackSpot)
	exitPx := q.Price
	if exitPx <= 0 {
		exitPx = fallbackSpot
	}
	grossProceeds := pos.Qty * exitPx
	netProceeds := math.Max(0, grossProceeds-SolanaFeeUSD)
	pnlUSD := netProceeds - pos.CostUSD - SolanaFeeUSD
	pnlPct := 0.0
	if pos.CostUSD > 0 {
		pnlPct = (pnlUSD / pos.CostUSD) * 100.0
	}

	tr := TradeRecord{
		ID:          e.nextID("tr"),
		Symbol:      pos.Symbol,
		Side:        "SELL",
		Strategy:    pos.Strategy,
		EntryPrice:  pos.EntryPrice,
		ExitPrice:   exitPx,
		CostUSD:     pos.CostUSD,
		ProceedsUSD: netProceeds,
		PnLUSD:      pnlUSD,
		PnLPct:      pnlPct,
		FeeUSD:      SolanaFeeUSD * 2,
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
	if ps, ok := e.pairs[pos.Symbol]; ok {
		ps.HasPosition = e.hasPositionLocked(pos.Symbol)
	}

	// Apply cooldown on same token after stop-out or structure-break loss
	if !isManualPosition(*pos) && (exitReason == "STOP" || exitReason == SellReasonBreakdown) {
		prof := profileFor(e.profile)
		if e.cooldownUntil == nil {
			e.cooldownUntil = make(map[string]int64)
		}
		e.cooldownUntil[pos.Symbol] = nowUnix() + int64(prof.CooldownMin*60)
	}

	sign := "+"
	tone := "green"
	badge := "SELL"
	kind := "sell"
	if pnlUSD < 0 {
		sign = ""
		tone = "red"
		if exitReason == "STOP" || exitReason == SellReasonBreakdown {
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
	return &tr, nil
}

func (e *Engine) SetProfile(profile string) error {
	if !validProfile(profile) {
		return fmt.Errorf("perfil inválido: %s", profile)
	}
	e.mu.Lock()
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
		eq += pos.Qty * px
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
		if px > pos.PeakPrice {
			pos.PeakPrice = px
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
		val := pos.Qty * px
		pos.UnrealizedUSD = val - pos.CostUSD - SolanaFeeUSD*2
		if pos.CostUSD > 0 {
			pos.UnrealizedPct = (pos.UnrealizedUSD / pos.CostUSD) * 100.0
		}
	}
}

func (e *Engine) Status() StatusResponse {
	e.mu.RLock()
	defer e.mu.RUnlock()

	tokens := tokensForUniverse(e.universe)
	pairs := make([]PairSnapshot, 0, len(tokens))
	for _, t := range tokens {
		if ps, ok := e.pairs[t.Symbol]; ok {
			cp := *ps
			cp.HasPosition = e.hasPositionLocked(t.Symbol)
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

	return StatusResponse{
		Running:        e.running,
		Universe:       e.universe,
		Mode:           ChartMode,
		Profile:        normalizeProfile(e.profile),
		SolGateOK:      e.solGateOK,
		SolGateNote:    e.solGateNote,
		CashUSD:        e.cashUSD,
		EquityUSD:      eq,
		StartingUSD:    e.startingUSD,
		TotalPnLUSD:    pnl,
		Multiple:       mult,
		SessionStartTS: e.sessionStartTS,
		ServerTimeTS:   nowUnix(),
		LastCycleTS:    e.lastCycleTS,
		CycleCount:     e.cycleCount,
		ActiveStage:    e.activeStage,
		Connected:      e.connected,
		LastError:      e.lastError,
		Banner:         e.banner,
		Counters:       e.counters,
		Pairs:          pairs,
		Positions:      posCopy,
		Trades:         tradesCopy,
		Feed:           feedCopy,
	}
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
