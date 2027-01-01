package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"
)

// Desk runs Simulação and Operação Real as two independent engines.
type Desk struct {
	mu       sync.Mutex
	view     string
	paper    *Engine
	real     *Engine
	statePath string
	saveMu   sync.Mutex
	simSnap  PersistedState
	realSnap PersistedState
	stopCh   chan struct{}
}

type deskFile struct {
	Version  int             `json:"version"`
	ViewMode string          `json:"view_mode,omitempty"`
	MEXC     MEXCConfig      `json:"mexc"`
	Capital  CapitalConfig   `json:"capital,omitempty"`
	Sim      *PersistedState `json:"sim,omitempty"`
	Real     *PersistedState `json:"real,omitempty"`
}

func newBlankEngine(market *MarketClient, statePath string, mode string) *Engine {
	e := &Engine{
		market:        market,
		statePath:     statePath,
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
			Text: "Análise Gráfica · pronto · clique em Iniciar bot",
			TS:   nowUnix(),
		},
		sessionStartTS: nowUnix(),
		pairs:          make(map[string]*PairSnapshot, len(AllTokens)),
		stopCh:         make(chan struct{}),
		wakeCh:         make(chan struct{}, 4),
		tradeMode:      mode,
		newsMode:       NewsModeShield,
		profitSmart:    true,
		dexMeta:        map[string]DexCandidate{},
	}
	if mode == TradeModeReal {
		e.universe = "forex"
	}
	for _, t := range AllTokens {
		e.pairs[t.Symbol] = &PairSnapshot{
			Symbol: t.Symbol, Mint: t.Mint, Group: t.Group, AssetClass: t.AssetClass,
			Regime: "Carregando", SignalNote: "buscando velas 1h/15m/5m...",
		}
	}
	e.mexcCfg = normalizeMEXCConfig(MEXCConfig{})
	e.mexcClient = NewMEXCClient("", "")
	e.capitalCfg = normalizeCapitalConfig(CapitalConfig{Demo: true, Epic: CapitalDefaultEpic, MarginPct: CapitalDefaultMargin})
	e.capitalClient = NewCapitalClient(e.capitalCfg)
	e.dex = NewDexScreenerClient()
	return e
}

func NewDesk() *Desk {
	market := NewMarketClient()
	news := &newsCache{url: NewsCalendarURL, client: &http.Client{Timeout: 8 * time.Second}}
	dex := NewDexScreenerClient()
	path := resolveStatePath()
	d := &Desk{
		view:      TradeModePaper,
		statePath: path,
		stopCh:    make(chan struct{}),
	}
	d.paper = newBlankEngine(market, path, TradeModePaper)
	d.real = newBlankEngine(market, path, TradeModeReal)
	d.paper.news = news
	d.real.news = news
	d.paper.dex = dex
	d.real.dex = dex
	d.paper.desk = d
	d.real.desk = d
	phantomWallet.load()
	d.load()
	d.paper.tradeMode = TradeModePaper
	d.paper.mexcCfg.LiveEnabled = false
	d.real.tradeMode = TradeModeReal
	d.real.mexcCfg.LiveEnabled = d.real.mexcConfiguredLocked()
	d.seedSnaps()
	go d.paper.backgroundLoop()
	go d.real.backgroundLoop()
	go d.paper.RefreshMarketOnly()
	go d.real.RefreshMarketOnly()
	if d.real.realBrokerReadyLocked() {
		go d.real.refreshRealBalance(true)
	}
	return d
}

// deskFromEngine wraps a test engine as the Simulação book and adds a separate Real book.
func deskFromEngine(e *Engine) *Desk {
	if e.market == nil {
		e.market = NewMarketClient()
	}
	if e.statePath == "" {
		e.statePath = resolveStatePath()
	}
	real := newBlankEngine(e.market, e.statePath, TradeModeReal)
	if e.news != nil {
		real.news = e.news
	} else if real.news == nil {
		shared := &newsCache{url: NewsCalendarURL, client: &http.Client{Timeout: 8 * time.Second}}
		e.news = shared
		real.news = shared
	}
	real.mexcCfg = e.mexcCfg
	real.mexcClient = e.mexcClient
	real.capitalCfg = e.capitalCfg
	real.capitalClient = e.capitalClient
	d := &Desk{view: TradeModePaper, paper: e, real: real, statePath: e.statePath, stopCh: make(chan struct{})}
	e.desk = d
	real.desk = d
	e.tradeMode = TradeModePaper
	e.mexcCfg.LiveEnabled = false
	real.tradeMode = TradeModeReal
	real.mexcCfg.LiveEnabled = real.mexcConfiguredLocked()
	return d
}

func (d *Desk) Active() *Engine {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.view == TradeModeReal {
		return d.real
	}
	return d.paper
}

func (d *Desk) SetView(mode string) error {
	mode = normalizeTradeMode(mode)
	d.mu.Lock()
	if mode == TradeModeReal && !d.real.realBrokerReady() {
		d.mu.Unlock()
		return fmt.Errorf("configure Capital.com or a Phantom wallet before real mode")
	}
	d.view = mode
	d.mu.Unlock()
	if mode == TradeModeReal {
		d.real.refreshRealBalance(true)
	}
	d.paper.mu.Lock()
	d.paper.saveStateLocked()
	d.paper.mu.Unlock()
	return nil
}

func (e *Engine) mexcConfigured() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.mexcConfiguredLocked()
}

func (e *Engine) realBrokerReady() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.realBrokerReadyLocked()
}

func (d *Desk) Status() StatusResponse {
	active := d.Active()
	st := active.Status()
	d.mu.Lock()
	st.ViewMode = d.view
	st.TradeMode = d.view
	d.mu.Unlock()
	st.SimRunning = d.paper.isRunning()
	st.RealRunning = d.real.isRunning()
	if st.TradeMode == TradeModeReal {
		real := d.real.Status()
		st.RealEquityUSD = real.RealEquityUSD
		st.RealStartingUSD = real.RealStartingUSD
		st.RealPnLUSD = real.RealPnLUSD
		st.MEXC = real.MEXC
		st.Capital = real.Capital
	} else {
		st.MEXC = d.real.MEXCStatus()
		st.MEXC.LiveEnabled = false
		st.Capital = d.real.CapitalStatus()
		st.Capital.LiveEnabled = false
	}
	if st.Capital.Configured {
		st.RealBroker = "capital"
	} else if st.RealBroker == "mexc" {
		st.RealBroker = ""
	}
	return st
}

func (d *Desk) Start() { d.Active().Start() }
func (d *Desk) Stop()  { d.Active().Stop() }

func (d *Desk) SetMode(mode string) error { return d.Active().SetMode(mode) }
func (d *Desk) SetProfile(profile string) error { return d.Active().SetProfile(profile) }
func (d *Desk) SetForexLeverage(v float64) error { return d.Active().SetForexLeverage(v) }
func (d *Desk) SetUniverse(univ string) error { return d.Active().SetUniverse(univ) }
func (d *Desk) RunCycle() { d.Active().RunCycle() }
func (d *Desk) SimBuy(symbol string, amount float64) (*Position, error) {
	return d.Active().SimBuy(symbol, amount)
}
func (d *Desk) SimShort(symbol string, amount float64) (*Position, error) {
	return d.Active().SimShort(symbol, amount)
}
func (d *Desk) SimClose(id string) (*TradeRecord, error) { return d.Active().SimClose(id) }
func (d *Desk) balanceEditBlocked() bool { return d.Active().balanceEditBlocked() }
func (d *Desk) SetStartingBalance(v float64) error { return d.Active().SetStartingBalance(v) }
func (d *Desk) Reset() { d.Active().Reset() }
func (d *Desk) SetServerURL(u string) {
	d.paper.SetServerURL(u)
	d.real.SetServerURL(u)
}
func (d *Desk) SetDailyProfitTarget(v float64) error { return d.Active().SetDailyProfitTarget(v) }
func (d *Desk) SetDailyProfitSmart(v bool) { d.Active().SetDailyProfitSmart(v) }
func (d *Desk) ResumeProfitTargetToday() { d.Active().ResumeProfitTargetToday() }
func (d *Desk) SetNewsMode(mode string) { d.Active().SetNewsMode(mode) }
func (d *Desk) refreshNewsCalendar() {
	d.paper.refreshNewsCalendar()
	d.real.mu.Lock()
	d.real.newsEvents = append([]NewsEvent(nil), d.paper.newsEvents...)
	d.real.mu.Unlock()
}
func (d *Desk) FlushState() {
	d.paper.FlushState()
	d.real.FlushState()
}
func (d *Desk) mt5Engine() *Engine {
	if d.real.isRunning() {
		return d.real
	}
	if d.paper.isRunning() {
		return d.paper
	}
	return d.Active()
}

func (d *Desk) Shutdown() {
	d.paper.Shutdown()
	d.real.Shutdown()
}

func (d *Desk) SaveMEXCConfig(in MEXCConfig) MEXCStatus {
	st := d.real.SaveMEXCConfig(in)
	d.paper.mu.Lock()
	d.paper.mexcCfg = d.real.mexcCfg
	d.paper.mexcCfg.LiveEnabled = false
	d.paper.tradeMode = TradeModePaper
	if d.paper.mexcClient == nil {
		d.paper.mexcClient = NewMEXCClient(d.paper.mexcCfg.APIKey, d.paper.mexcCfg.SecretKey)
	} else {
		d.paper.mexcClient.APIKey = d.paper.mexcCfg.APIKey
		d.paper.mexcClient.SecretKey = d.paper.mexcCfg.SecretKey
	}
	d.paper.saveStateLocked()
	d.paper.mu.Unlock()
	d.real.mu.Lock()
	d.real.tradeMode = TradeModeReal
	d.real.mexcCfg.LiveEnabled = d.real.mexcConfiguredLocked()
	d.real.saveStateLocked()
	d.real.mu.Unlock()
	st.LiveEnabled = d.real.mexcConfigured()
	return st
}

func (d *Desk) saveFromLocked(e *Engine) {
	snap := e.persistedSnapshotLocked()
	d.saveMu.Lock()
	defer d.saveMu.Unlock()
	if e == d.real {
		d.realSnap = snap
	} else {
		d.simSnap = snap
	}
	d.mu.Lock()
	view := d.view
	d.mu.Unlock()
	file := deskFile{
		Version:  StateVersion,
		ViewMode: view,
		MEXC:     d.realSnap.MEXC,
		Capital:  d.realSnap.Capital,
		Sim:      &d.simSnap,
		Real:     &d.realSnap,
	}
	file.MEXC.LiveEnabled = false
	file.Capital.LiveEnabled = d.realSnap.Capital.LiveEnabled
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return
	}
	tmp := d.statePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, d.statePath)
	}
}

func (d *Desk) load() {
	data, err := os.ReadFile(d.statePath)
	if err != nil {
		return
	}
	var file deskFile
	if err := json.Unmarshal(data, &file); err == nil && file.Sim != nil && file.Real != nil {
		d.applyEngine(d.paper, *file.Sim, TradeModePaper)
		d.applyEngine(d.real, *file.Real, TradeModeReal)
		d.simSnap = *file.Sim
		d.realSnap = *file.Real
		if file.MEXC.APIKey != "" || file.MEXC.SecretKey != "" {
			d.paper.mexcCfg = normalizeMEXCConfig(file.MEXC)
			d.real.mexcCfg = normalizeMEXCConfig(file.MEXC)
		}
		if file.Capital.configured() || file.Real.Capital.configured() {
			cfg := file.Capital
			if !cfg.configured() {
				cfg = file.Real.Capital
			}
			d.paper.capitalCfg = normalizeCapitalConfig(cfg)
			d.real.capitalCfg = normalizeCapitalConfig(cfg)
			d.paper.capitalCfg.LiveEnabled = false
		}
		d.view = normalizeTradeMode(file.ViewMode)
		if d.view == TradeModeReal && !d.real.realBrokerReadyLocked() {
			d.real.banner = BannerState{Kind: "scan", Text: "Operação Real selecionada · configure Capital.com ou a carteira Phantom", TS: nowUnix()}
		}
		d.paper.mu.Lock()
		d.paper.seedJournalLocked()
		d.paper.mu.Unlock()
		d.real.mu.Lock()
		d.real.seedJournalLocked()
		d.real.mu.Unlock()
		d.syncClients()
		d.seedSnaps()
		return
	}
	var legacy PersistedState
	if err := json.Unmarshal(data, &legacy); err != nil {
		return
	}
	active := TradeModePaper
	if normalizeTradeMode(legacy.TradeMode) == TradeModeReal {
		active = TradeModeReal
	}
	if active == TradeModeReal {
		d.applyEngine(d.real, legacy, TradeModeReal)
		copied := legacy
		copied.Positions = nil
		copied.Trades = nil
		copied.Feed = nil
		copied.CashUSD = StartingBalance
		copied.StartingUSD = StartingBalance
		copied.TradeMode = TradeModePaper
		d.applyEngine(d.paper, copied, TradeModePaper)
	} else {
		d.applyEngine(d.paper, legacy, TradeModePaper)
		copied := legacy
		copied.Positions = nil
		copied.Trades = nil
		copied.Feed = nil
		copied.Universe = "forex"
		copied.TradeMode = TradeModeReal
		d.applyEngine(d.real, copied, TradeModeReal)
	}
	d.view = active
	if d.view == TradeModeReal && !d.real.realBrokerReadyLocked() {
		d.real.banner = BannerState{Kind: "scan", Text: "Operação Real selecionada · configure Capital.com ou a carteira Phantom", TS: nowUnix()}
	}
	d.paper.mu.Lock()
	d.paper.seedJournalLocked()
	d.paper.mu.Unlock()
	d.real.mu.Lock()
	d.real.seedJournalLocked()
	d.real.mu.Unlock()
	d.syncClients()
	d.seedSnaps()
}

func (d *Desk) seedSnaps() {
	d.paper.mu.Lock()
	d.simSnap = d.paper.persistedSnapshotLocked()
	d.paper.mu.Unlock()
	d.real.mu.Lock()
	d.realSnap = d.real.persistedSnapshotLocked()
	d.real.mu.Unlock()
}

func (d *Desk) applyEngine(e *Engine, ps PersistedState, mode string) {
	e.applyPersistedState(ps)
	e.tradeMode = mode
	e.mexcCfg.LiveEnabled = mode == TradeModeReal && e.mexcConfiguredLocked() && !e.capitalCfg.LiveEnabled
	if mode != TradeModeReal {
		e.capitalCfg.LiveEnabled = false
	}
	e.capitalClient = NewCapitalClient(e.capitalCfg)
	e.running = false
}

func (d *Desk) syncClients() {
	cfg := normalizeMEXCConfig(d.real.mexcCfg)
	d.paper.mexcCfg = cfg
	d.paper.mexcCfg.LiveEnabled = false
	d.real.mexcCfg = cfg
	d.real.mexcCfg.LiveEnabled = cfg.APIKey != "" && cfg.SecretKey != ""
	d.paper.mexcClient = NewMEXCClient(cfg.APIKey, cfg.SecretKey)
	d.real.mexcClient = NewMEXCClient(cfg.APIKey, cfg.SecretKey)
	d.syncCapitalFeed()
}

func (d *Desk) syncCapitalFeed() {
	if d.real == nil || d.real.market == nil {
		return
	}
	cfg := normalizeCapitalConfig(d.real.capitalCfg)
	if !cfg.configured() {
		d.real.market.SetCapitalFeed(nil, "")
		return
	}
	if d.real.capitalClient == nil {
		d.real.capitalClient = NewCapitalClient(cfg)
	}
	d.real.market.SetCapitalFeed(d.real.capitalClient, cfg.Epic)
}
