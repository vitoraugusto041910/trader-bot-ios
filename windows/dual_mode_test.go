package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func readDeskSim(t *testing.T, path string) PersistedState {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file deskFile
	if err := json.Unmarshal(data, &file); err == nil && file.Sim != nil {
		return *file.Sim
	}
	var ps PersistedState
	_ = json.Unmarshal(data, &ps)
	return ps
}

func TestDeskModesRunAndConfigureIndependently(t *testing.T) {
	paper := newTradeModeEngine(t, 20)
	paper.universe = "memecoins"
	paper.profile = ProfileMedium
	d := deskFromEngine(paper)

	d.paper.Start()
	if err := d.SetView(TradeModeReal); err != nil {
		t.Fatal(err)
	}
	if err := d.SetUniverse("forex"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetProfile(ProfileAggressive); err != nil {
		t.Fatal(err)
	}
	if err := d.SetForexLeverage(50); err != nil {
		t.Fatal(err)
	}
	d.SetNewsMode(NewsModeHunter)
	d.Start()

	if !d.paper.isRunning() || !d.real.isRunning() {
		t.Fatal("os dois modos deveriam poder operar ao mesmo tempo")
	}
	if d.paper.universe != "memecoins" || d.real.universe != "forex" {
		t.Fatalf("universos misturados: sim=%s real=%s", d.paper.universe, d.real.universe)
	}
	if d.paper.profile != ProfileMedium || d.real.profile != ProfileAggressive {
		t.Fatalf("perfis misturados: sim=%s real=%s", d.paper.profile, d.real.profile)
	}
	if d.real.forexLeverage != 50 || d.paper.forexLeverage == 50 {
		t.Fatalf("alavancagem vazou entre modos: sim=%.0f real=%.0f", d.paper.forexLeverage, d.real.forexLeverage)
	}
	if normalizeNewsMode(d.real.newsMode) != NewsModeHunter || normalizeNewsMode(d.paper.newsMode) == NewsModeHunter {
		t.Fatalf("radar de notícias vazou: sim=%s real=%s", d.paper.newsMode, d.real.newsMode)
	}

	st := d.Status()
	if !st.SimRunning || !st.RealRunning || st.TradeMode != TradeModeReal || st.Universe != "forex" {
		t.Fatalf("status da visão real incorreto: %+v", st)
	}

	if err := d.SetView(TradeModePaper); err != nil {
		t.Fatal(err)
	}
	if !d.real.isRunning() {
		t.Fatal("trocar de aba não pode pausar a Operação Real")
	}
	d.Stop()
	if d.paper.isRunning() || !d.real.isRunning() {
		t.Fatal("pausar deve afetar só o modo visível")
	}
	st = d.Status()
	if st.SimRunning || !st.RealRunning || st.Universe != "memecoins" {
		t.Fatalf("visão simulação após pausa: %+v", st)
	}
}

func TestDeskRealModeRejectsBalanceAndPaperNeverGoesLive(t *testing.T) {
	paper := newTradeModeEngine(t, 15)
	d := deskFromEngine(paper)
	if err := d.paper.SetStartingBalance(250); err != nil {
		t.Fatal(err)
	}
	if err := d.SetView(TradeModeReal); err != nil {
		t.Fatal(err)
	}
	if err := d.SetStartingBalance(300); err == nil {
		t.Fatal("Operação Real deve recusar edição de saldo")
	}
	d.Reset()
	if d.real.startingUSD == 300 {
		t.Fatal("reset real não pode alterar o saldo MEXC")
	}
	if d.paper.mexcCfg.LiveEnabled {
		t.Fatal("Simulação nunca pode ligar ordens reais na MEXC")
	}
	if d.real.mexcCfg.LiveEnabled || !d.real.capitalCfg.LiveEnabled {
		t.Fatal("Operação Real com chaves deve manter execução MEXC ligada")
	}
	if err := d.SetView(TradeModePaper); err != nil {
		t.Fatal(err)
	}
	if d.real.mexcCfg.LiveEnabled || !d.real.capitalCfg.LiveEnabled {
		t.Fatal("voltar a ver Simulação não pode desligar a execução real")
	}
}

func TestDeskMigratesLegacyStateWithoutLosingMEXCKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	legacy := PersistedState{
		CashUSD: 180, StartingUSD: 200, Universe: "majors", Profile: ProfileConservative,
		TradeMode: TradeModePaper, NewsMode: NewsModeOff, ForexLeverage: 10,
		DailyProfitTargetUSD: 40,
		MEXC: MEXCConfig{APIKey: "abc", SecretKey: "secret-key", Symbol: "XAU_USDT", MarginPct: 25},
		Version: 4,
	}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	market := NewMarketClient()
	d := &Desk{view: TradeModePaper, statePath: path, stopCh: make(chan struct{})}
	d.paper = newBlankEngine(market, path, TradeModePaper)
	d.real = newBlankEngine(market, path, TradeModeReal)
	d.paper.desk = d
	d.real.desk = d
	d.load()
	if d.paper.universe != "majors" || d.paper.startingUSD != 200 || d.paper.cashUSD != 180 {
		t.Fatalf("migração da simulação perdeu estado: univ=%s start=%.0f cash=%.0f", d.paper.universe, d.paper.startingUSD, d.paper.cashUSD)
	}
	if d.real.mexcCfg.APIKey != "abc" || d.real.mexcCfg.SecretKey != "secret-key" {
		t.Fatal("migração perdeu as chaves MEXC")
	}
	if d.paper.mexcCfg.LiveEnabled {
		t.Fatal("simulação migrada não pode ficar ao vivo")
	}
	if d.real.universe != "forex" {
		t.Fatalf("modo real migrado deveria começar no ouro, veio %s", d.real.universe)
	}
	if d.paper.dailyProfitTarget != 40 || d.real.dailyProfitTarget != 40 {
		t.Fatal("meta diária deveria ser copiada na migração")
	}
}
