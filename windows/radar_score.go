package main

import (
	"math"
	"sort"
)

type radarMetrics struct {
	ATR       float64
	Momentum  float64
	Volume    float64
	RSI       float64
	Analysis  float64
	Spread    float64
	Liquidity float64
	Change    float64
	Trend     string
	Ready     bool
}

func metricsFromPair(ps *PairSnapshot) radarMetrics {
	var m radarMetrics
	if ps == nil {
		return m
	}
	m.Spread = ps.SpreadPct
	m.Liquidity = ps.LiquidityUSD
	m.Change = ps.ChangePct
	m.RSI = ps.RSI
	if ps.Analysis != nil {
		m.ATR = ps.Analysis.ATR15mPct
		m.Volume = ps.Analysis.VolRatio
		m.RSI = ps.Analysis.RSI15m
		m.Analysis = float64(ps.Analysis.Score)
		m.Trend = ps.Analysis.Trend1h
		if ps.Analysis.RSI15m > 0 || ps.Analysis.ATR15mPct > 0 || ps.Analysis.Score > 0 {
			m.Ready = len(ps.Candles) >= 8 || ps.Price > 0
		}
	}
	if !m.Ready && len(ps.Candles) >= 16 && ps.Price > 0 {
		m.Ready = true
		if m.ATR <= 0 {
			m.ATR = candleATRPct(ps.Candles)
		}
		if m.Analysis <= 0 {
			m.Analysis = 45
		}
	}
	if m.Volume <= 0 {
		m.Volume = 1
	}
	return m
}

func candleATRPct(candles []Candle) float64 {
	if len(candles) < 5 {
		return 0
	}
	start := len(candles) - 14
	if start < 1 {
		start = 1
	}
	sum := 0.0
	n := 0
	for i := start; i < len(candles); i++ {
		prev := candles[i-1].Close
		if prev <= 0 {
			continue
		}
		tr := candles[i].High - candles[i].Low
		if d := math.Abs(candles[i].High - prev); d > tr {
			tr = d
		}
		if d := math.Abs(candles[i].Low - prev); d > tr {
			tr = d
		}
		sum += tr / prev * 100
		n++
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func scoreRadarMetrics(m radarMetrics, profile string) (potential, risk, ev float64) {
	momentum := m.Change
	if m.Trend == "Alta" {
		momentum += 0.8
	} else if m.Trend == "Baixa" {
		momentum -= 0.8
	}
	setup := ""
	if m.Volume >= 1.4 && m.Change > 0.6 {
		setup = "breakout"
	} else if m.RSI > 0 && m.RSI < 38 {
		setup = "pullback"
	}
	potential = potentialScore(m.ATR, momentum, m.Volume, setup)
	if m.RSI >= 70 {
		potential *= 0.82
	}
	if potential < 0.2 {
		potential = 0.2
	}
	liq := m.Liquidity
	if liq <= 0 {
		liq = 8_000_000
	}
	risk = riskScore(m.ATR, liq, m.Spread, 24*120, 8, "safe", 1)
	analysis := m.Analysis
	if analysis <= 0 {
		analysis = 40
	}
	cost := math.Max(0.04, m.Spread)
	ev = expectedValue(potential, risk, cost, analysis, profile)
	return potential, risk, ev
}

func venueCapFor(profile string) int {
	if normalizeProfile(profile) == ProfileConservative {
		return 1
	}
	return 2
}

func applyRadarSelection(rows []RadarRow, profile string) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].EV > rows[j].EV })
	maxOpen := profileFor(profile).MaxOpen
	capN := venueCapFor(profile)
	picked := 0
	venueN := map[string]int{}
	for i := range rows {
		row := &rows[i]
		if row.Status == "filtrado" || row.Why == "sem dados" {
			row.Picked = false
			row.Status = "filtrado"
			continue
		}
		if !row.Picked && row.Status != "observando" {
			row.Status = "filtrado"
			row.Picked = false
			continue
		}
		venue := row.Venue
		if venue == "phantom" || venue == "pump.fun" {
			venue = "dex"
		}
		if picked < maxOpen && venueN[venue] < capN {
			row.Picked = true
			row.Status = "escolhido"
			if row.Why == "" || row.Why == "passou no filtro do perfil" {
				row.Why = "cabe no limite do perfil"
			}
			picked++
			venueN[venue]++
			continue
		}
		row.Picked = false
		row.Status = "observando"
		row.Why = "observando · passou no filtro"
	}
}

func (e *Engine) rescoreRadarFromPairs() {
	e.mu.Lock()
	defer e.mu.Unlock()
	profile := e.profile
	for i := range e.radar {
		row := &e.radar[i]
		ps := e.pairs[row.Symbol]
		m := metricsFromPair(ps)
		if !m.Ready {
			row.Potential = 0
			row.EV = 0
			row.Picked = false
			row.Status = "filtrado"
			if row.Venue == "capital" && (ps == nil || ps.Price <= 0) {
				row.Why = "sem dados · Capital desconectada"
			} else {
				row.Why = "sem dados"
			}
			continue
		}
		pot, risk, ev := scoreRadarMetrics(m, profile)
		row.Potential = pot
		row.RiskScore = risk
		row.RiskLevel = riskLevelOf(risk)
		row.EV = ev
		row.RankScore = ev
		row.Opportunity = m.Analysis
		ok, why := profileAllows(profile, row.Venue, row.Category, row.Liquidity, row.AgeHours, row.Venue != "dex" || row.Category == "majors" || row.Category == "both" || row.Category == "memecoins" && row.Liquidity >= 8_000_000)
		if row.Venue == "capital" {
			ok, why = profileAllows(profile, "capital", row.Category, 20_000_000, 24*400, true)
		}
		if ok && risk > profileRiskCap(profile) {
			ok, why = false, "risco acima do teto do perfil"
		}
		if ok && ev <= 0 {
			ok, why = false, "valor esperado não positivo"
		}
		row.Picked = ok
		row.Status = "observando"
		if !ok {
			row.Status = "filtrado"
		}
		row.Why = why
	}
	applyRadarSelection(e.radar, profile)
}
