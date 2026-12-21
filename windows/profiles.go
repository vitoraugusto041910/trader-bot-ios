package main

import "fmt"

// RiskProfile — v3.0 perfis de risco para o motor de Análise Gráfica (Conservador / Mediano / Arriscado).
type RiskProfile struct {
	ID                string
	Label             string
	Abbr              string
	SizePct           float64 // % do patrimônio por posição
	MaxOpen           int
	MaxSpreadPct      float64 // limite máximo de spread ida-e-volta (%)
	MinBuyScore       int     // nota mínima (0..100) para comprar
	MinRR             float64 // relação risco/retorno mínima até a resistência
	MaxRSI            float64 // teto de RSI(14) no 15m para evitar comprar esticado
	SLMinPct          float64 // stop loss mínimo (%)
	SLMaxPct          float64 // stop loss máximo (%)
	ATRMult           float64 // multiplicador de ATR(14) para stop dinâmico
	TrailActPct       float64 // ativação do trailing stop (%)
	TrailDistPct      float64 // distância do trailing stop (%)
	CooldownMin       int     // pausa (min) no mesmo token após stop loss
	MaxHoldMin        int     // limite de segurança de permanência (min)
	AllowCounterTrend bool    // permite reversão muito forte contra 1h de baixa
}

const (
	ProfileConservative = "conservative"
	ProfileMedium       = "medium"
	ProfileAggressive   = "aggressive"
	DefaultProfile      = ProfileMedium
	MinOrderUSD         = 5.0
)

var riskProfiles = map[string]RiskProfile{
	ProfileConservative: {
		ID: ProfileConservative, Label: "Conservador", Abbr: "Cons.",
		SizePct: 15, MaxOpen: 1, MaxSpreadPct: 0.25,
		MinBuyScore: 74, MinRR: 1.50, MaxRSI: 68,
		SLMinPct: 1.8, SLMaxPct: 3.8, ATRMult: 1.8,
		TrailActPct: 2.4, TrailDistPct: 1.2,
		CooldownMin: 45, MaxHoldMin: 24 * 60,
		AllowCounterTrend: false,
	},
	ProfileMedium: {
		ID: ProfileMedium, Label: "Mediano", Abbr: "Med.",
		SizePct: 20, MaxOpen: 2, MaxSpreadPct: 0.30,
		MinBuyScore: 65, MinRR: 1.25, MaxRSI: 72,
		SLMinPct: 2.2, SLMaxPct: 5.0, ATRMult: 2.0,
		TrailActPct: 3.0, TrailDistPct: 1.6,
		CooldownMin: 30, MaxHoldMin: 36 * 60,
		AllowCounterTrend: true,
	},
	ProfileAggressive: {
		ID: ProfileAggressive, Label: "Arriscado", Abbr: "Arrisc.",
		SizePct: 30, MaxOpen: 3, MaxSpreadPct: 0.35,
		MinBuyScore: 56, MinRR: 1.05, MaxRSI: 75,
		SLMinPct: 2.8, SLMaxPct: 6.5, ATRMult: 2.2,
		TrailActPct: 3.8, TrailDistPct: 2.0,
		CooldownMin: 15, MaxHoldMin: 48 * 60,
		AllowCounterTrend: true,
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
	return fmt.Sprintf("%s · mão %.0f%% · máx %d pos · nota ≥%d · spread ≤%.2f%%",
		p.Label, p.SizePct, p.MaxOpen, p.MinBuyScore, p.MaxSpreadPct)
}
