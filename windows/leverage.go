package main

import (
	"fmt"
	"math"
)

// v3.2.0: alavancagem configurável do XAUUSD + liquidação por margem isolada.
const (
	// LiqMarginFrac: a posição é liquidada quando a perda não realizada consome ~90% da margem (≈10% de margem de manutenção).
	LiqMarginFrac = 0.90
	// SLMaxLiqFrac / SLTightLiqFrac: se o stop do perfil ficar além de 0.80/L, aperta para 0.75/L (o SL dispara antes da liquidação).
	SLMaxLiqFrac   = 0.80
	SLTightLiqFrac = 0.75
	// ExitReasonLiquidation é o motivo gravado quando o preço cruza o preço de liquidação.
	ExitReasonLiquidation = "LIQUIDAÇÃO (margem esgotada)"
)

// validForexLeverageSetting: 0 = Auto (padrão do perfil 2x/3x/5x) ou 5, 10, 20, 50, 100, 1000 (v3.3.1).
func validForexLeverageSetting(v float64) bool {
	return v == 0 || v == 5 || v == 10 || v == 20 || v == 50 || v == 100 || v == 1000
}

func normalizeForexLeverageSetting(v float64) float64 {
	if validForexLeverageSetting(v) {
		return v
	}
	return 0
}

// effectiveForexLeverage devolve a alavancagem usada nas NOVAS posições XAUUSD.
func effectiveForexLeverage(setting float64, prof RiskProfile) float64 {
	if setting == 5 || setting == 10 || setting == 20 || setting == 50 || setting == 100 || setting == 1000 {
		return setting
	}
	lev := prof.ForexLeverage
	if lev <= 0 {
		lev = 3.0
	}
	return lev
}

// liquidationPrice: LONG entry*(1-0.90/L), SHORT entry*(1+0.90/L). 0 quando não há alavancagem (>1x).
func liquidationPrice(entry float64, side string, leverage float64) float64 {
	if leverage <= 1.0 || entry <= 0 {
		return 0
	}
	if side == SideShort {
		return entry * (1.0 + LiqMarginFrac/leverage)
	}
	return entry * (1.0 - LiqMarginFrac/leverage)
}

// clampForexSLPct aperta o stop (em %) para ficar dentro da liquidação.
func clampForexSLPct(slPct, leverage float64) float64 {
	if leverage <= 1.0 || slPct <= 0 {
		return slPct
	}
	if slPct > SLMaxLiqFrac/leverage*100.0 {
		return SLTightLiqFrac / leverage * 100.0
	}
	return slPct
}

func isLiquidated(pos Position, px float64) bool {
	// Moedas spot nunca liquidam: a alavancagem vale só para XAUUSD.
	if !pos.IsForex() || pos.Leverage <= 1.0 || px <= 0 {
		return false
	}
	liq := liquidationPrice(pos.EntryPrice, pos.NormalizedSide(), pos.Leverage)
	if liq <= 0 {
		return false
	}
	if pos.NormalizedSide() == SideShort {
		return px >= liq
	}
	return px <= liq
}

func (p Position) liqPrice() float64 {
	return liquidationPrice(p.EntryPrice, p.NormalizedSide(), p.Leverage)
}

// effectiveSpotLeverage: memecoins, majors e radar DEX ficam sempre em 1x.
// O seletor de alavancagem vale só para XAUUSD.
func effectiveSpotLeverage(setting float64) float64 {
	_ = setting
	return 1
}

// spotCoinTo1x converte uma posição de moeda aberta com alavancagem antiga para spot 1x.
// Mantém cost_usd, recalcula qty = cost/entry e remove o preço de liquidação.
func spotCoinTo1x(pos *Position) {
	if pos == nil || pos.IsForex() {
		return
	}
	pos.Leverage = 1
	if pos.EntryPrice > 0 && pos.CostUSD > 0 {
		pos.Qty = pos.CostUSD / pos.EntryPrice
	}
	pos.NotionalUSD = pos.CostUSD
	pos.LiqPrice = 0
}

func leveragedMarginPnL(pos Position, exitPx float64) float64 {
	pnl := (exitPx - pos.EntryPrice) * pos.Qty
	if pos.NormalizedSide() == SideShort {
		pnl = (pos.EntryPrice - exitPx) * pos.Qty
	}
	if pnl < -pos.CostUSD {
		return -pos.CostUSD
	}
	return pnl
}

func formatLev(v float64) string {
	return fmt.Sprintf("%.0fx", v)
}

func roundLev(v float64) float64 { return math.Round(v*100) / 100 }

// effectiveForexLeverageLocked: chamador deve segurar e.mu.
func (e *Engine) effectiveForexLeverageLocked() float64 {
	return effectiveForexLeverage(normalizeForexLeverageSetting(e.forexLeverage), profileFor(e.profile))
}

// SetForexLeverage define a alavancagem das NOVAS posições XAUUSD (0 = Auto/perfil, 5, 10, 20, 50, 100, 1000).
// Posições já abertas mantêm a alavancagem com que foram abertas.
func (e *Engine) SetForexLeverage(v float64) error {
	if !validForexLeverageSetting(v) {
		return fmt.Errorf("alavancagem inválida: %s (use Auto, 5x, 10x, 20x, 50x, 100x ou 1000x)", formatLev(v))
	}
	e.mu.Lock()
	e.forexLeverage = v
	eff := e.effectiveForexLeverageLocked()
	label := "Auto (perfil " + formatLev(profileFor(e.profile).ForexLeverage) + ")"
	if v > 0 {
		label = formatLev(v)
	}
	e.banner = BannerState{
		Kind: "scan",
		Text: "Alavancagem XAU: " + label + " · XAU " + formatLev(eff) + " · moedas sempre 1x · posições abertas mantidas",
		TS:   nowUnix(),
	}
	e.pushFeedLocked("SCAN", "PARES", "Alavancagem XAU: "+label+" · XAU "+formatLev(eff)+" · moedas sempre 1x", formatLev(eff), "blue")
	e.saveStateLocked()
	e.mu.Unlock()
	return nil
}
