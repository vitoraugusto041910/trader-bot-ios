package main

import "fmt"

// RiskProfile — v3.1 perfis de risco para o motor de Análise Gráfica (Solana + XAUUSD Forex/CFD).
type RiskProfile struct {
	ID                string
	Label             string
	Abbr              string
	SizePct           float64 // % do patrimônio por posição (margem)
	MaxOpen           int
	MaxSpreadPct      float64 // limite máximo de spread Solana (%)
	MinBuyScore       int     // nota mínima (0..100) para comprar/short
	MinRR             float64 // relação risco/retorno mínima
	MaxRSI            float64 // teto de RSI(14) no 15m para LONG
	MinShortRSI       float64 // piso de RSI(14) no 15m para SHORT (Forex)
	SLMinPct          float64 // stop loss mínimo Solana (%)
	SLMaxPct          float64 // stop loss máximo Solana (%)
	ATRMult           float64 // multiplicador de ATR(14) para stop dinâmico
	TrailActPct       float64 // ativação do trailing stop Solana (%)
	TrailDistPct      float64 // distância do trailing stop Solana (%)
	CooldownMin       int     // pausa (min) no mesmo ativo após stop loss
	MaxHoldMin        int     // limite de segurança de permanência (min)
	AllowCounterTrend bool    // permite reversão muito forte contra 1h
	// Forex / Ouro (XAUUSD) — volatilidade mais limpa e alavancagem segura
	ForexLeverage     float64 // 2x / 3x / 5x
	ForexMaxSpreadPct float64 // spread máximo Forex (%)
	ForexSLMinPct     float64 // stop loss mínimo no preço do ouro (%)
	ForexSLMaxPct     float64 // stop loss máximo no preço do ouro (%)
	ForexTrailActPct  float64 // ativação do trailing stop no preço do ouro (%)
	ForexTrailDistPct float64 // distância do trailing stop no preço do ouro (%)
	ForexRiskPct      float64 // sugestão de risco por trade para MT5 (%)
}

const (
	ProfileConservative = "conservative"
	ProfileMedium       = "medium"
	ProfileAggressive   = "aggressive"
	ProfileSuperRisk    = "super_risky"
	DefaultProfile      = ProfileMedium
	MinOrderUSD         = 5.0
)

var riskProfiles = map[string]RiskProfile{
	ProfileConservative: {
		ID: ProfileConservative, Label: "Conservador", Abbr: "Cons.",
		SizePct: 15, MaxOpen: 1, MaxSpreadPct: 0.25,
		MinBuyScore: 74, MinRR: 1.50, MaxRSI: 68, MinShortRSI: 32,
		SLMinPct: 1.8, SLMaxPct: 3.8, ATRMult: 1.8,
		TrailActPct: 2.4, TrailDistPct: 1.2,
		CooldownMin: 45, MaxHoldMin: 24 * 60,
		AllowCounterTrend: false,
		ForexLeverage:     2.0, ForexMaxSpreadPct: 0.12,
		ForexSLMinPct: 0.35, ForexSLMaxPct: 1.00,
		ForexTrailActPct: 0.55, ForexTrailDistPct: 0.28,
		ForexRiskPct: 0.5,
	},
	ProfileMedium: {
		ID: ProfileMedium, Label: "Mediano", Abbr: "Med.",
		SizePct: 20, MaxOpen: 2, MaxSpreadPct: 0.30,
		MinBuyScore: 65, MinRR: 1.05, MaxRSI: 72, MinShortRSI: 28,
		SLMinPct: 2.2, SLMaxPct: 5.0, ATRMult: 2.0,
		TrailActPct: 3.0, TrailDistPct: 1.6,
		CooldownMin: 30, MaxHoldMin: 36 * 60,
		AllowCounterTrend: true,
		ForexLeverage:     3.0, ForexMaxSpreadPct: 0.15,
		ForexSLMinPct: 0.45, ForexSLMaxPct: 1.35,
		ForexTrailActPct: 0.70, ForexTrailDistPct: 0.35,
		ForexRiskPct: 1.0,
	},
	ProfileAggressive: {
		ID: ProfileAggressive, Label: "Arriscado", Abbr: "Arrisc.",
		SizePct: 30, MaxOpen: 3, MaxSpreadPct: 0.35,
		MinBuyScore: 56, MinRR: 0.85, MaxRSI: 75, MinShortRSI: 26,
		SLMinPct: 2.8, SLMaxPct: 6.5, ATRMult: 2.2,
		TrailActPct: 3.8, TrailDistPct: 2.0,
		CooldownMin: 15, MaxHoldMin: 48 * 60,
		AllowCounterTrend: true,
		ForexLeverage:     5.0, ForexMaxSpreadPct: 0.20,
		ForexSLMinPct: 0.60, ForexSLMaxPct: 1.80,
		ForexTrailActPct: 0.90, ForexTrailDistPct: 0.45,
		ForexRiskPct: 1.5,
	},
	ProfileSuperRisk: {
		ID: ProfileSuperRisk, Label: "Super arriscado", Abbr: "Super",
		SizePct: 30, MaxOpen: 5, MaxSpreadPct: 0.75,
		MinBuyScore: 0, MinRR: 0, MaxRSI: 100, MinShortRSI: 0,
		SLMinPct: 4.5, SLMaxPct: 9.0, ATRMult: 2.8,
		TrailActPct: 2.0, TrailDistPct: 1.0,
		CooldownMin: 0, MaxHoldMin: 15,
		AllowCounterTrend: true,
		ForexLeverage: 5.0, ForexMaxSpreadPct: 0.35,
		ForexSLMinPct: 1.00, ForexSLMaxPct: 2.40,
		ForexTrailActPct: 0.40, ForexTrailDistPct: 0.20,
		ForexRiskPct: 1.5,
	},
}

func validProfile(p string) bool {
	_, ok := riskProfiles[p]
	return ok
}

func normalizeProfile(p string) string {
	if validProfile(p) {
		return p
	}
	return DefaultProfile
}

func profileFor(p string) RiskProfile {
	return riskProfiles[normalizeProfile(p)]
}

func profileTag(tag, profile string) string {
	return tag + " · " + profileFor(profile).Abbr
}

// positionSizeUSD = % do patrimônio do perfil (mín. $5, limitado ao caixa livre menos a taxa).
func positionSizeUSD(equity, cash float64, p RiskProfile) float64 {
	size := equity * p.SizePct / 100.0
	if size < MinOrderUSD {
		size = MinOrderUSD
	}
	avail := cash - SolanaFeeUSD
	if size > avail {
		size = avail
	}
	if size < 0 {
		size = 0
	}
	return size
}

func (p RiskProfile) summary() string {
	if p.ID == ProfileSuperRisk {
		return fmt.Sprintf("%s · mão %.0f%% · máx %d pos · tendência confirmada no 1s · XAU %.0fx",
			p.Label, p.SizePct, p.MaxOpen, p.ForexLeverage)
	}
	return fmt.Sprintf("%s · mão %.0f%% · máx %d pos · nota ≥%d · XAU %.0fx",
		p.Label, p.SizePct, p.MaxOpen, p.MinBuyScore, p.ForexLeverage)
}
