package main

import "fmt"

// Isolated-margin constants shared with the iOS chart engine (v3.2).
const (
	liqMarginFrac         = 0.90
	slMaxLiqFrac          = 0.80
	slTightLiqFrac        = 0.75
	ExitReasonLiquidation = "LIQUIDAÇÃO (margem esgotada)"
)

func validForexLeverageSetting(v float64) bool {
	switch v {
	case 0, 5, 10, 20, 50:
		return true
	default:
		return false
	}
}

func normalizeForexLeverageSetting(v float64) float64 {
	if validForexLeverageSetting(v) {
		return v
	}
	return 0
}

func effectiveForexLeverage(setting float64, prof RiskProfile) float64 {
	switch setting {
	case 5, 10, 20, 50:
		return setting
	}
	if prof.ForexLeverage > 0 {
		return prof.ForexLeverage
	}
	return 3
}

func (e *Engine) effectiveForexLeverageLocked() float64 {
	return effectiveForexLeverage(e.forexLeverage, profileFor(e.profile))
}

func (e *Engine) SetForexLeverage(v float64) error {
	if !validForexLeverageSetting(v) {
		return fmt.Errorf("alavancagem inválida: use 0 (Auto), 5, 10, 20 ou 50")
	}
	e.mu.Lock()
	e.forexLeverage = v
	e.saveStateLocked()
	e.mu.Unlock()
	return nil
}

func liquidationPrice(entry float64, side string, leverage float64) float64 {
	if !(leverage > 1) || !(entry > 0) {
		return 0
	}
	if side == SideShort {
		return entry * (1.0 + liqMarginFrac/leverage)
	}
	return entry * (1.0 - liqMarginFrac/leverage)
}

func clampForexSLPct(slPct, leverage float64) float64 {
	if !(leverage > 1) || !(slPct > 0) {
		return slPct
	}
	if slPct > slMaxLiqFrac/leverage*100.0 {
		return slTightLiqFrac / leverage * 100.0
	}
	return slPct
}

func (p Position) liqPrice() float64 {
	if !p.IsForex() {
		return 0
	}
	return liquidationPrice(p.EntryPrice, p.NormalizedSide(), p.Leverage)
}

func isLiquidated(pos Position, px float64) bool {
	if !pos.IsForex() || !(pos.Leverage > 1) || !(px > 0) {
		return false
	}
	liq := liquidationPrice(pos.EntryPrice, pos.NormalizedSide(), pos.Leverage)
	if !(liq > 0) {
		return false
	}
	if pos.NormalizedSide() == SideShort {
		return px >= liq
	}
	return px <= liq
}
