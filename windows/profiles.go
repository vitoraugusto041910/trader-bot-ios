package main

import "fmt"

// RiskProfile — v2.3 perfis de risco (Conservador / Mediano / Arriscado).
// "medium" (Mediano) preserva exatamente as regras v2.2 validadas IS/OOS.
type RiskProfile struct {
	ID             string
	Label          string
	Abbr           string
	SizePct        float64 // % do patrimônio por posição
	MaxOpen        int
	Spread1hPct    float64 // limite de spread p/ Meme Sniper 1h e compra manual
	SpreadShortPct float64 // limite de spread p/ Bounce 15m, Dual 15m e Rápido 1m

	SniperLookback  int
	SniperVolMult   float64
	SolStrict       bool // true: SOL > EMA20 && ret4h > SolRet4h; false: SOL > EMA20 || ret4h > SolRet4h
	SolRet4h        float64
	SniperSL        float64
	SniperTrailAct  float64
	SniperTrailDist float64

	BounceRSI     float64
	BounceSL      float64
	BounceMaxHold int

	FastLookback  int
	FastVolMult   float64
	FastRSI       float64
	FastSL        float64
	FastTP        float64
	FastTrailAct  float64
	FastTrailDist float64
	FastMaxHold   int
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
		SizePct: 15, MaxOpen: 1, Spread1hPct: 0.25, SpreadShortPct: 0.20,
		SniperLookback: 20, SniperVolMult: 1.8, SolStrict: true, SolRet4h: -1.0,
		SniperSL: 3.5, SniperTrailAct: 3.0, SniperTrailDist: 2.0,
		BounceRSI: 22, BounceSL: 1.2, BounceMaxHold: 12 * 60,
		FastLookback: 10, FastVolMult: 1.8, FastRSI: 22,
		FastSL: 1.0, FastTP: 1.5, FastTrailAct: 0.9, FastTrailDist: 0.45, FastMaxHold: 20,
	},
	ProfileMedium: {
		ID: ProfileMedium, Label: "Mediano", Abbr: "Med.",
		SizePct: 20, MaxOpen: 2, Spread1hPct: 0.30, SpreadShortPct: 0.25,
		SniperLookback: 20, SniperVolMult: 1.6, SolStrict: false, SolRet4h: -2.0,
		SniperSL: 4.5, SniperTrailAct: 4.0, SniperTrailDist: 3.0,
		BounceRSI: 25, BounceSL: 1.5, BounceMaxHold: 12 * 60,
		FastLookback: 10, FastVolMult: 1.5, FastRSI: 25,
		FastSL: 1.2, FastTP: 1.8, FastTrailAct: 1.1, FastTrailDist: 0.55, FastMaxHold: 30,
	},
	ProfileAggressive: {
		ID: ProfileAggressive, Label: "Arriscado", Abbr: "Arrisc.",
		SizePct: 30, MaxOpen: 3, Spread1hPct: 0.35, SpreadShortPct: 0.30,
		SniperLookback: 12, SniperVolMult: 1.3, SolStrict: false, SolRet4h: -3.5,
		SniperSL: 6.0, SniperTrailAct: 5.0, SniperTrailDist: 3.5,
		BounceRSI: 30, BounceSL: 2.2, BounceMaxHold: 16 * 60,
		FastLookback: 6, FastVolMult: 1.25, FastRSI: 30,
		FastSL: 1.6, FastTP: 2.6, FastTrailAct: 1.5, FastTrailDist: 0.75, FastMaxHold: 45,
	},
}

func validProfile(p string) bool {
	_, ok := riskProfiles[p]
	return ok
}

// normalizeProfile maps empty/unknown profiles (new installs, migrated v2.2 states) to Mediano.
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
	return fmt.Sprintf("%s · mão %.0f%% · máx %d pos · spread ≤%.2f%%/%.2f%%", p.Label, p.SizePct, p.MaxOpen, p.Spread1hPct, p.SpreadShortPct)
}
