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
	mode           string // "dual", "meme_sniper", "bounce", "fast"
	profile        string // "conservative", "medium", "aggressive" (v2.3)
	solGateOK      bool
	solGateNote    string
	cashUSD        float64
	startingUSD    float64
	positions      []Position
	trades         []TradeRecord
	feed           []FeedEvent
	counters       Counters
	banner         BannerState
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
		market:      NewMarketClient(),
		statePath:   resolveStatePath(),
		running:     false,
		universe:    "all",
		mode:        "dual",
		profile:     DefaultProfile,
		solGateOK:   true,
		solGateNote: "SOL 1h: aguardando leitura",
		cashUSD:     StartingBalance,
		startingUSD: StartingBalance,
		activeStage: "Idle",
		banner: BannerState{
			Kind: "scan",
			Text: "Dual (1h+15m) v2 · pronto · clique em Iniciar bot para simular",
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
			SignalNote: "buscando cotações...",
			Readiness:  20,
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
	if ps.Mode != "" {
		e.mode = migrateMode(ps.Mode) // legacy v1 "rg2" -> "dual"; "fast" is valid again (v2.2)
	}
	e.profile = normalizeProfile(ps.Profile) // v2.2 states (sem perfil) -> Mediano
	if ps.Version < 2 {
		// One-time upgrade to v2 defaults: Dual (1h+15m) on Todos.
		e.mode = "dual"
		e.universe = "all"
	}
	e.positions = ps.Positions
	e.trades = ps.Trades
	e.feed = ps.Feed
	e.counters = ps.Counters
	if ps.Banner.Text != "" {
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
		Mode:           e.mode,
		Profile:        normalizeProfile(e.profile),
		Positions:      e.positions,
		Trades:         e.trades,
		Feed:           e.feed,
		Counters:       e.counters,
		Banner:         e.banner,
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
	if len(e.feed) > 100 {
		e.feed = e.feed[:100]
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
	switch mode {
	case "dual":
		return "Dual (1h+15m)"
	case "meme_sniper":
		return "Meme Sniper (1h)"
	case "bounce":
		return "Bounce (15m)"
	case "fast":
		return "Rápido (1m)"
	default:
		return mode
	}
}

func (e *Engine) backgroundLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	lastMarketRefresh := time.Now()
	for {
		select {
		case <-e.stopCh:
			return
		case <-e.wakeCh:
			e.mu.RLock()
			isRunning := e.running
			e.mu.RUnlock()
			if isRunning {
				e.RunCycle()
				lastMarketRefresh = time.Now()
			}
		case <-ticker.C:
			e.mu.RLock()
			isRunning := e.running
			mode := e.mode
			lastCycle := e.lastCycleTS
			e.mu.RUnlock()

			if isRunning {
				interval := int64(60)
				if mode == "fast" {
					interval = 30 // Rápido (1m): ciclo rápido de 30s
				}
				if nowUnix()-lastCycle >= interval {
					e.RunCycle()
					lastMarketRefresh = time.Now()
				}
			} else if time.Since(lastMarketRefresh) >= 30*time.Second {
				e.RefreshPricesOnly()
				lastMarketRefresh = time.Now()
			}
		}
	}
}

func (e *Engine) Start() {
	e.mu.Lock()
	already := e.running
	e.running = true
	if e.sessionStartTS == 0 {
		e.sessionStartTS = nowUnix()
	}
	ml := e.modeLabel(e.mode)
	e.banner = BannerState{
		Kind: "scan",
		Text: fmt.Sprintf("Scout · operando automaticamente (%s)", ml),
		TS:   nowUnix(),
	}
	if !already {
		e.pushFeedLocked("SCAN", "SISTEMA", "Bot iniciado · "+ml, "ATIVO", "blue")
	}
	e.saveStateLocked()
	e.mu.Unlock()

	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

func (e *Engine) Stop() {
	e.mu.Lock()
	wasRunning := e.running
	e.running = false
	e.activeStage = "Idle"
	e.banner = BannerState{
		Kind: "scan",
		Text: "Pausado · clique em Iniciar bot para retomar",
		TS:   nowUnix(),
	}
	if wasRunning {
		e.pushFeedLocked("SCAN", "SISTEMA", "Bot pausado pelo usuário", "PAUSA", "gray")
	}
	e.saveStateLocked()
	e.mu.Unlock()
}

func (e *Engine) SetMode(mode string) error {
	if !validMode(mode) {
		return fmt.Errorf("modo inválido: %s", mode)
	}
	e.mu.Lock()
	changed := e.mode != mode
	e.mode = mode
	if changed {
		e.pushFeedLocked("SCAN", "MODO", "Alterado para "+e.modeLabel(mode), strings.ToUpper(mode), "blue")
	}
	e.saveStateLocked()
	e.mu.Unlock()

	go e.RefreshMarketOnly()
	return nil
}

func (e *Engine) SetUniverse(univ string) error {
	if univ != "memecoins" && univ != "majors" && univ != "all" {
		return fmt.Errorf("universo inválido: %s", univ)
	}
	e.mu.Lock()
	changed := e.universe != univ
	e.universe = univ
	label := "Memecoins (6 pares)"
	if univ == "majors" {
		label = "Majors (4 pares)"
	} else if univ == "all" {
		label = "Todos (9 pares)"
	}
	if changed {
		e.pushFeedLocked("SCAN", "UNIVERSO", "Alterado para "+label, strings.ToUpper(univ), "blue")
	}
	e.saveStateLocked()
	e.mu.Unlock()

	go e.RefreshMarketOnly()
	return nil
}

// Reset zera a sessão e volta o caixa ao saldo fictício escolhido (startingUSD), sem voltar a $100.
func (e *Engine) Reset() {
	e.mu.Lock()
	if !validSavedStartingUSD(e.startingUSD) {
		e.startingUSD = StartingBalance
	}
	e.resetSessionLocked(fmt.Sprintf("Saldo resetado para %s · pronto para simular", formatUSD(e.startingUSD)))
	e.saveStateLocked()
	e.mu.Unlock()
}

// resetSessionLocked limpa posições/trades/feed e coloca o caixa em startingUSD. Caller holds e.mu.
func (e *Engine) resetSessionLocked(bannerText string) {
	e.cashUSD = e.startingUSD
	e.positions = nil
	e.trades = nil
	e.feed = nil
	e.counters = Counters{}
	e.sessionStartTS = nowUnix()
	e.banner = BannerState{
		Kind: "scan",
		Text: bannerText,
		TS:   nowUnix(),
	}
	e.pushFeedLocked("SCAN", "RESET", "Conta de simulação zerada", formatUSD(e.startingUSD), "blue")
	for _, p := range e.pairs {
		p.HasPosition = false
	}
}

func (e *Engine) RefreshPricesOnly() {
	prices, err := e.market.GetPrices(AllTokens)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.lastError = err.Error()
		return
	}
	e.connected = true
	e.lastError = ""
	now := nowUnix()
	for sym, px := range prices {
		if ps, ok := e.pairs[sym]; ok {
			ps.Price = px
			ps.UpdatedAt = now
		}
	}
	e.updatePositionsMarkLocked(prices)
}

func (e *Engine) refreshSolGate() (bool, string) {
	solTok, ok := findToken("SOL")
	if !ok {
		return true, "SOL 1h: OK"
	}
	solRaw, err := e.market.GetCandles(solTok.Pool, "1h", 60)
	solCandles := closedCandles(solRaw, 3600, nowUnix())
	if err != nil || len(solCandles) < 21 {
		return true, "SOL 1h: OK (fallback)"
	}
	e.mu.RLock()
	prof := profileFor(e.profile)
	e.mu.RUnlock()
	gateOK, note := evaluateSolTrendGateP(solCandles, prof)
	e.mu.Lock()
	e.solGateOK = gateOK
	e.solGateNote = note
	e.mu.Unlock()
	return gateOK, note
}

func (e *Engine) timeframeForMode(mode string) (string, int) {
	if mode == "bounce" {
		return "15m", 160
	}
	if mode == "fast" {
		return "1m", 120
	}
	return "1h", 72
}

func (e *Engine) RefreshMarketOnly() {
	e.cycleMu.Lock()
	defer e.cycleMu.Unlock()

	e.setStage("Scout")
	prices, err := e.market.GetPrices(AllTokens)
	if err != nil {
		e.mu.Lock()
		e.lastError = err.Error()
		e.activeStage = "Idle"
		e.mu.Unlock()
		return
	}

	e.mu.Lock()
	now := nowUnix()
	for sym, px := range prices {
		if ps, ok := e.pairs[sym]; ok {
			ps.Price = px
			ps.UpdatedAt = now
		}
	}
	e.connected = true
	e.lastError = ""
	e.updatePositionsMarkLocked(prices)
	mode := e.mode
	univ := e.universe
	profID := normalizeProfile(e.profile)
	e.mu.Unlock()

	solOK := true
	if modeUsesSniper(mode) {
		solOK, _ = e.refreshSolGate()
	}
	tokens := tokensForUniverse(univ)
	now = nowUnix()

	for _, tok := range tokens {
		te := e.evaluateTokenV2(tok, mode, profID, solOK, now)
		e.mu.Lock()
		ps := e.pairs[tok.Symbol]
		if px := prices[tok.Symbol]; px > 0 {
			ps.Price = px
		}
		if te.spreadOK {
			ps.SpreadPct = te.spreadPct
			ps.SpreadBlocked = te.blocked
		}
		if te.haveData {
			candles := te.chart
			if len(candles) > 48 {
				ps.Candles = candles[len(candles)-48:]
			} else {
				ps.Candles = candles
			}
			firstClose := ps.Candles[0].Close
			lastClose := ps.Candles[len(ps.Candles)-1].Close
			if ps.Price <= 0 {
				ps.Price = lastClose
			}
			if firstClose > 0 {
				ps.ChangePct = (ps.Price - firstClose) / firstClose * 100.0
			}
			ps.Regime = te.ev.Regime
			ps.ADX = te.ev.ADX
			ps.RSI = te.ev.RSI
			ps.SignalNote = te.ev.Reason
			ps.Readiness = te.ev.Readiness
		}
		ps.UpdatedAt = nowUnix()
		e.mu.Unlock()
	}
	e.setStage("Idle")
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
	mode := e.mode
	univ := e.universe
	profID := normalizeProfile(e.profile)
	prof := profileFor(profID)
	for sym, px := range prices {
		if ps, ok := e.pairs[sym]; ok {
			ps.Price = px
		}
	}
	e.updatePositionsMarkLocked(prices)
	e.mu.Unlock()

	// Stage 1: Exit check on open positions (SL, live Trailing Stop, TP, Max Hold)
	e.setStage("Exit")
	e.checkExits(prices)

	solOK := true
	if modeUsesSniper(mode) {
		solOK, _ = e.refreshSolGate()
	}
	tokens := tokensForUniverse(univ)

	for _, tok := range tokens {
		e.setStage("Filter")
		te := e.evaluateTokenV2(tok, mode, profID, solOK, nowUnix())
		if !te.haveData {
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, "Sem velas GeckoTerminal", "BLOQ", "red")
			e.mu.Unlock()
			continue
		}
		candles := te.chart
		ev := te.ev

		if te.blocked {
			e.mu.Lock()
			e.counters.Analyzed++
			e.counters.Blocked++
			ps := e.pairs[tok.Symbol]
			ps.SpreadPct = te.spreadPct
			ps.SpreadBlocked = true
			if len(candles) > 48 {
				ps.Candles = candles[len(candles)-48:]
			} else {
				ps.Candles = candles
			}
			if ps.Candles[0].Close > 0 && ps.Price > 0 {
				ps.ChangePct = (ps.Price - ps.Candles[0].Close) / ps.Candles[0].Close * 100.0
			}
			ps.Regime = "Spread Alto"
			ps.SignalNote = te.blockNote
			ps.Readiness = 10
			ps.UpdatedAt = nowUnix()
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, te.blockNote, "BLOQ", "red")
			e.mu.Unlock()
			continue
		}

		e.setStage("Analyst")
		e.mu.Lock()
		e.counters.Analyzed++
		ps := e.pairs[tok.Symbol]
		if px := prices[tok.Symbol]; px > 0 {
			ps.Price = px
		} else {
			ps.Price = candles[len(candles)-1].Close
		}
		if te.spreadOK {
			ps.SpreadPct = te.spreadPct
			ps.SpreadBlocked = false
		}
		if len(candles) > 48 {
			ps.Candles = candles[len(candles)-48:]
		} else {
			ps.Candles = candles
		}
		if ps.Candles[0].Close > 0 {
			ps.ChangePct = (ps.Price - ps.Candles[0].Close) / ps.Candles[0].Close * 100.0
		}
		ps.Regime = ev.Regime
		ps.ADX = ev.ADX
		ps.RSI = ev.RSI
		ps.SignalNote = ev.Reason
		ps.Readiness = ev.Readiness
		ps.UpdatedAt = nowUnix()

		alreadyOpen := e.hasPositionLocked(tok.Symbol)
		openCount := len(e.positions)
		cash := e.cashUSD
		equity := e.equityLocked()
		isRunning := e.running
		e.mu.Unlock()

		if !ev.ShouldBuy {
			e.mu.Lock()
			e.counters.Skipped++
			e.pushFeedLocked("SKIP", "$"+tok.Symbol, ev.Reason, "SKIP", "gray")
			e.mu.Unlock()
			continue
		}
		if !isRunning {
			continue
		}
		if alreadyOpen {
			e.mu.Lock()
			e.counters.Skipped++
			e.pushFeedLocked("SKIP", "$"+tok.Symbol, "Já posicionado em $"+tok.Symbol, "HOLD", "gray")
			e.mu.Unlock()
			continue
		}
		if openCount >= prof.MaxOpen {
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, fmt.Sprintf("%s · sinal, mas limite de %d posição(ões) aberta(s) (%s)", te.tag, prof.MaxOpen, prof.Label), "BLOQ", "red")
			e.mu.Unlock()
			continue
		}
		if cash < 5.0+SolanaFeeUSD {
			e.mu.Lock()
			e.counters.Blocked++
			e.pushFeedLocked("FILTER", "$"+tok.Symbol, "Saldo livre insuficiente", "BLOQ", "red")
			e.mu.Unlock()
			continue
		}

		// Stage 3: Sniper execution
		e.setStage("Sniper")
		orderUSD := positionSizeUSD(equity, cash, prof)
		tag := profileTag(te.tag, profID)
		_, _ = e.executeBuy(tok, orderUSD, tag, "["+tag+"] "+ev.Reason, ev.SLPct, ev.TPPct, ev.TrailActPct, ev.TrailDistPct, ev.MaxHoldMin, ps.Price)
	}

	e.mu.Lock()
	e.cycleCount++
	e.lastCycleTS = nowUnix()
	e.activeStage = "Idle"
	if e.running && e.banner.Kind == "scan" {
		if len(e.positions) > 0 {
			e.banner = BannerState{
				Kind: "scan",
				Text: fmt.Sprintf("Exit · monitorando %d posição(ões) com SL/trailing ao vivo", len(e.positions)),
				TS:   nowUnix(),
			}
		} else {
			e.banner = BannerState{
				Kind: "scan",
				Text: fmt.Sprintf("Scout · ciclo #%d · escaneando %d pares (%s)", e.cycleCount, len(tokens), e.modeLabel(mode)),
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
	curMode := e.mode
	profID := normalizeProfile(e.profile)
	prof := profileFor(profID)
	if amountUSD <= 0 {
		amountUSD = positionSizeUSD(e.equityLocked(), cash, prof)
	}
	spot := e.pairs[tok.Symbol].Price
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

	// Global spread guard: manual buys are blocked when the live Jupiter round-trip spread > 0.30%.
	if sp, sErr := e.market.GetRoundTripSpreadPct(tok); sErr == nil && sp > prof.Spread1hPct {
		msg := fmt.Sprintf("⛔ Compra manual bloqueada: spread $%s %.2f%% > %.2f%% (%s)", tok.Symbol, sp, prof.Spread1hPct, prof.Label)
		e.mu.Lock()
		e.banner = BannerState{Kind: "stop", Text: msg, TS: nowUnix()}
		e.pushFeedLocked("FILTER", "$"+tok.Symbol, msg, "BLOQ", "red")
		e.saveStateLocked()
		e.mu.Unlock()
		return nil, fmt.Errorf("%s", msg)
	}
	_ = curMode
	// Manual buys use the active profile's Meme Sniper exit profile (max 48h) and are tagged "Manual · <perfil>".
	slPct, tpPct, trailAct, trailDist, maxHold := prof.SniperSL, 0.0, prof.SniperTrailAct, prof.SniperTrailDist, 48*60
	strat := profileTag("Manual", profID)
	pos, err := e.executeBuy(tok, amountUSD, strat, "Compra manual de teste", slPct, tpPct, trailAct, trailDist, maxHold, spot)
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
		Text: fmt.Sprintf("✔ COMPRA $%s · $%.2f · %s · %s", tok.Symbol, amountUSD, q.Route, strategy),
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
		ps.Price = exitPx
	}

	sign := "+"
	if pnlUSD < 0 {
		sign = ""
	}
	valStr := fmt.Sprintf("%s$%.2f", sign, pnlUSD)
	if pnlUSD >= 0 && exitReason != "STOP" {
		e.banner = BannerState{
			Kind: "sell",
			Text: fmt.Sprintf("✔ VENDIDO $%s %s$%.2f (%s%.2f%%) · %s · %s", pos.Symbol, sign, pnlUSD, sign, pnlPct, exitReason, pos.Strategy),
			TS:   nowUnix(),
		}
		e.pushFeedLocked("SELL", "$"+pos.Symbol, fmt.Sprintf("%s · %s · %s", exitReason, pos.Strategy, q.Route), valStr, "green")
	} else {
		e.banner = BannerState{
			Kind: "stop",
			Text: fmt.Sprintf("▲ %s $%s %s$%.2f (%s%.2f%%) · %s", exitReason, pos.Symbol, sign, pnlUSD, sign, pnlPct, pos.Strategy),
			TS:   nowUnix(),
		}
		e.pushFeedLocked("STOP", "$"+pos.Symbol, fmt.Sprintf("%s · %s · %s", exitReason, pos.Strategy, q.Route), valStr, "red")
	}
	e.saveStateLocked()
	e.mu.Unlock()
	return &tr, nil
}

// SetProfile switches the risk profile. Open positions keep their own SL/TP/trailing/max hold and tag.
func (e *Engine) SetProfile(profile string) error {
	if !validProfile(profile) {
		return fmt.Errorf("perfil inválido: %s", profile)
	}
	e.mu.Lock()
	changed := normalizeProfile(e.profile) != profile
	e.profile = profile
	if changed {
		p := profileFor(profile)
		e.pushFeedLocked("SCAN", "PERFIL", "Alterado para "+p.summary()+" · posições abertas mantêm suas regras", strings.ToUpper(p.Abbr), "blue")
	}
	e.saveStateLocked()
	e.mu.Unlock()

	go e.RefreshMarketOnly()
	return nil
}

// equityLocked = caixa + valor marcado das posições abertas. Caller holds e.mu.
func (e *Engine) equityLocked() float64 {
	eq := e.cashUSD
	for _, p := range e.positions {
		px := p.CurrentPrice
		if px <= 0 {
			px = p.EntryPrice
		}
		eq += p.Qty * px
	}
	return eq
}

func (e *Engine) hasPositionLocked(sym string) bool {
	for _, p := range e.positions {
		if p.Symbol == sym {
			return true
		}
	}
	return false
}

func (e *Engine) updatePositionsMarkLocked(prices map[string]float64) {
	for i := range e.positions {
		p := &e.positions[i]
		if px := prices[p.Symbol]; px > 0 {
			p.CurrentPrice = px
		}
		if p.CurrentPrice > 0 && p.EntryPrice > 0 {
			if p.CurrentPrice > p.PeakPrice {
				p.PeakPrice = p.CurrentPrice
			}
			// Live trailing stop update
			if p.TrailActPct > 0 && p.TrailDistPct > 0 {
				peakGainPct := (p.PeakPrice/p.EntryPrice - 1.0) * 100.0
				if peakGainPct >= p.TrailActPct {
					newSL := p.PeakPrice * (1.0 - p.TrailDistPct/100.0)
					if newSL > p.StopLoss {
						p.StopLoss = newSL
						p.TrailingActive = true
					}
				}
			}
			val := p.Qty * p.CurrentPrice
			p.UnrealizedUSD = val - p.CostUSD
			p.UnrealizedPct = (p.CurrentPrice/p.EntryPrice - 1.0) * 100.0
		}
	}
}

func (e *Engine) Status() StatusResponse {
	e.mu.RLock()
	defer e.mu.RUnlock()

	equity := e.cashUSD
	posOut := make([]Position, len(e.positions))
	for i, p := range e.positions {
		posOut[i] = p
		equity += p.Qty * p.CurrentPrice
	}

	activeToks := tokensForUniverse(e.universe)
	pairsOut := make([]PairSnapshot, 0, len(activeToks))
	for _, t := range activeToks {
		if ps, ok := e.pairs[t.Symbol]; ok {
			cp := *ps
			cp.HasPosition = e.hasPositionLocked(t.Symbol)
			pairsOut = append(pairsOut, cp)
		}
	}

	tradesOut := make([]TradeRecord, len(e.trades))
	copy(tradesOut, e.trades)

	feedOut := make([]FeedEvent, len(e.feed))
	copy(feedOut, e.feed)

	totalPnL := equity - e.startingUSD
	mult := 1.0
	if e.startingUSD > 0 {
		mult = equity / e.startingUSD
	}

	return StatusResponse{
		Running:        e.running,
		Universe:       e.universe,
		Mode:           e.mode,
		Profile:        normalizeProfile(e.profile),
		SolGateOK:      e.solGateOK,
		SolGateNote:    e.solGateNote,
		CashUSD:        e.cashUSD,
		EquityUSD:      equity,
		StartingUSD:    e.startingUSD,
		TotalPnLUSD:    totalPnL,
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
		Pairs:          pairsOut,
		Positions:      posOut,
		Trades:         tradesOut,
		Feed:           feedOut,
	}
}

// ---------------- v2: mode helpers + per-token evaluation ----------------

func validMode(m string) bool {
	return m == "dual" || m == "meme_sniper" || m == "bounce" || m == "fast"
}

// migrateMode maps the legacy v1 "rg2" mode (and anything unknown) to the v2 default.
// "fast" (Rápido 1m) is a first-class mode again since v2.2.
func migrateMode(m string) string {
	if validMode(m) {
		return m
	}
	return "dual"
}

func modeUsesSniper(mode string) bool { return mode == "dual" || mode == "meme_sniper" }
func modeUsesBounce(mode string) bool { return mode == "dual" || mode == "bounce" }
func modeUsesFast(mode string) bool   { return mode == "fast" }

type tokenEval struct {
	ev        SignalEval
	buyEngine string // "A" (Meme Sniper 1h), "B" (Bounce 15m) or "F" (Rápido 1m)
	tag       string // strategy tag stored on the position
	chart     []Candle
	haveData  bool
	spreadPct float64
	spreadOK  bool // spread measured successfully
	blocked   bool // no engine of this mode may enter (spread)
	blockNote string
}

func engineTag(mode, eng string) string {
	if mode == "dual" {
		if eng == "A" {
			return "Dual/1h"
		}
		return "Dual/15m"
	}
	if mode == "fast" || eng == "F" {
		return "Rápido 1m"
	}
	if eng == "A" {
		return "Meme Sniper"
	}
	return "Bounce 15m"
}

// evaluateTokenV2 fetches closed candles + live spread and evaluates the engine(s) of the current mode.
func (e *Engine) evaluateTokenV2(tok TokenConfig, mode string, profile string, solOK bool, now int64) tokenEval {
	te := tokenEval{}
	prof := profileFor(profile)
	if sp, err := e.market.GetRoundTripSpreadPct(tok); err == nil {
		te.spreadPct = sp
		te.spreadOK = true
	}
	useA := modeUsesSniper(mode)
	useB := modeUsesBounce(mode)
	useF := modeUsesFast(mode)
	fAllowed := useF && (!te.spreadOK || te.spreadPct <= prof.SpreadShortPct)
	aAllowed := useA && (!te.spreadOK || te.spreadPct <= prof.Spread1hPct)
	bAllowed := useB && (!te.spreadOK || te.spreadPct <= prof.SpreadShortPct)

	var evA, evB SignalEval
	var c1h, c15 []Candle
	okA, okB := false, false
	if useA {
		if raw, err := e.market.GetCandles(tok.Pool, "1h", 72); err == nil && len(raw) > 0 {
			c1h = raw
			closed := closedCandles(raw, 3600, now)
			evA = evaluateMemeSniper1hP(closed, solOK, prof)
			okA = true
		}
	}
	if useB {
		if raw, err := e.market.GetCandles(tok.Pool, "15m", 160); err == nil && len(raw) > 0 {
			c15 = raw
			closed := closedCandles(raw, 900, now)
			evB = evaluateBounce15mP(closed, prof)
			okB = true
		}
	}
	var evF SignalEval
	var c1m []Candle
	okF := false
	if useF {
		if raw, err := e.market.GetCandles(tok.Pool, "1m", 120); err == nil && len(raw) > 0 {
			c1m = raw
			closed := closedCandles(raw, 60, now)
			evF = evaluateFast1mP(closed, prof)
			okF = true
		}
		te.haveData = okF
		te.chart = c1m
		if !fAllowed {
			te.blocked = true
			te.blockNote = fmt.Sprintf("Spread %.2f%% > %.2f%% (bloqueado p/ Rápido 1m)", te.spreadPct, prof.SpreadShortPct)
		}
		if fAllowed && okF && evF.ShouldBuy {
			te.ev = evF
			te.buyEngine = "F"
		} else {
			te.ev = evF
		}
		if te.buyEngine != "" {
			te.tag = engineTag(mode, te.buyEngine)
		}
		if te.blocked {
			te.ev.Regime = "Spread Alto"
			te.ev.Reason = te.blockNote
			te.ev.Readiness = 10
			te.ev.ShouldBuy = false
		}
		return te
	}
	te.haveData = okA || okB
	if mode == "bounce" {
		te.chart = c15
	} else if len(c1h) > 0 {
		te.chart = c1h
	} else {
		te.chart = c15
	}

	switch {
	case useA && useB:
		if !aAllowed && !bAllowed {
			te.blocked = true
			te.blockNote = fmt.Sprintf("Spread %.2f%% > %.2f%% (bloqueado p/ Dual 1h e 15m)", te.spreadPct, prof.SpreadShortPct)
		}
	case useA:
		if !aAllowed {
			te.blocked = true
			te.blockNote = fmt.Sprintf("Spread %.2f%% > %.2f%% (bloqueado)", te.spreadPct, prof.Spread1hPct)
		}
	case useB:
		if !bAllowed {
			te.blocked = true
			te.blockNote = fmt.Sprintf("Spread %.2f%% > %.2f%% (bloqueado p/ Bounce 15m)", te.spreadPct, prof.SpreadShortPct)
		}
	}

	// Choose signal: Engine A first, then Engine B.
	if aAllowed && okA && evA.ShouldBuy {
		te.ev = evA
		te.buyEngine = "A"
	} else if bAllowed && okB && evB.ShouldBuy {
		te.ev = evB
		te.buyEngine = "B"
	} else {
		// display
		switch {
		case useA && useB:
			base := evA
			if !okA && okB {
				base = evB
			}
			parts := []string{}
			if okA {
				a := evA.Reason
				if !aAllowed {
					a = fmt.Sprintf("spread %.2f%% > %.2f%% bloq.", te.spreadPct, prof.Spread1hPct)
				}
				parts = append(parts, "1h: "+a)
			}
			if okB {
				b := evB.Reason
				if !bAllowed {
					b = fmt.Sprintf("spread %.2f%% > %.2f%% bloq.", te.spreadPct, prof.SpreadShortPct)
				} else if evB.ShouldBuy {
					b = evB.Reason
				}
				parts = append(parts, "15m: "+b)
			}
			base.Reason = strings.Join(parts, " | ")
			base.Regime = "Dual 1h+15m"
			if okB && evB.Readiness > base.Readiness {
				base.Readiness = evB.Readiness
			}
			if okB && !okA {
				base.RSI = evB.RSI
			}
			te.ev = base
		case useA:
			te.ev = evA
		default:
			te.ev = evB
		}
	}
	if te.buyEngine != "" {
		te.tag = engineTag(mode, te.buyEngine)
	}
	if te.blocked {
		te.ev.Regime = "Spread Alto"
		te.ev.Reason = te.blockNote
		te.ev.Readiness = 10
		te.ev.ShouldBuy = false
	}
	return te
}

// FlushState grava o estado atual em disco (usado antes de reiniciar para atualizar).
func (e *Engine) FlushState() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.saveStateLocked()
}
