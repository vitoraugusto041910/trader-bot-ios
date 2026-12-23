package main

// rewardMultiple is the clean ATR reward/risk used for take-profit.
func rewardMultiple(prof RiskProfile) float64 {
	switch prof.ID {
	case ProfileAggressive:
		return 1.6
	case ProfileConservative:
		return 2.2
	default:
		return 2.0
	}
}

func atrStopPct(atrPct float64, prof RiskProfile, forex bool) float64 {
	minPct, maxPct := prof.SLMinPct, prof.SLMaxPct
	if forex {
		minPct, maxPct = prof.ForexSLMinPct, prof.ForexSLMaxPct
	}
	return round2(clampF(atrPct*prof.ATRMult, minPct, maxPct))
}

func takeProfitPct(slPct float64, prof RiskProfile) float64 {
	if slPct <= 0 {
		return 0
	}
	return round2(slPct * rewardMultiple(prof))
}

// srSoftPenalty treats SUP/RES as a score weight, never as a hard entry block.
func srSoftPenalty(prof RiskProfile, distOppositePct float64, forex bool) int {
	near := 0.80
	if forex {
		near = 0.28
	}
	if distOppositePct <= 0 || distOppositePct >= near {
		return 0
	}
	switch prof.ID {
	case ProfileAggressive:
		return 2
	case ProfileConservative:
		return 12
	default:
		return 6
	}
}

const (
	SellReasonStructureFlipLong  = "🔄 Virada de estrutura (15m/5m) — encerrando LONG contra a tendência"
	SellReasonStructureFlipShort = "🔄 Virada de estrutura (15m/5m) — encerrando SHORT contra a tendência"
	structureFlipMinHoldSec      = 150
)

// hourlyDrag is the score penalty from a lagging 1h trend.
// A live 15m + momentum reversal reduces that drag so the entry is not stuck just under the threshold.
func hourlyDrag(prof RiskProfile, reversal bool) int {
	if !reversal {
		return 20
	}
	switch prof.ID {
	case ProfileAggressive:
		return 4
	case ProfileMedium:
		return 10
	default:
		return 18
	}
}

func bullishReversalLive(struct15m string, momBull bool, rsi float64) bool {
	return struct15m == TrendUp && momBull && rsi > 55
}

func bearishReversalLive(struct15m string, momBear bool, rsi float64) bool {
	return struct15m == TrendDown && momBear && rsi < 45
}

func reversalClearsHourlyVeto(prof RiskProfile, reversal bool) bool {
	if !reversal {
		return false
	}
	return prof.ID == ProfileAggressive || prof.ID == ProfileMedium
}

func structureFlipAgainstShort(struct15m string, momBull bool, rsi float64, heldSec int64) bool {
	if struct15m != TrendUp || !momBull || rsi < 57 {
		return false
	}
	return heldSec >= structureFlipMinHoldSec || rsi >= 60
}

func structureFlipAgainstLong(struct15m string, momBear bool, rsi float64, heldSec int64) bool {
	if struct15m != TrendDown || !momBear || rsi > 43 {
		return false
	}
	return heldSec >= structureFlipMinHoldSec || rsi <= 40
}

func momentumBull(lastClose, lastOpen, ema9, ema21 float64) bool {
	return lastClose > ema9 && ema9 > ema21 && lastClose > lastOpen
}

func momentumBear(lastClose, lastOpen, ema9, ema21 float64) bool {
	return lastClose < ema9 && ema9 < ema21 && lastClose < lastOpen
}

// profileConfirmsLong applies the caution ladder. SUP/RES never hard-blocks.
func profileConfirmsLong(prof RiskProfile, trend1h, struct15m string, momBull, momBear bool) bool {
	switch prof.ID {
	case ProfileAggressive:
		return true
	case ProfileConservative:
		return trend1h == TrendUp && struct15m == TrendUp && momBull
	default:
		if struct15m == TrendDown || momBear {
			return false
		}
		return trend1h == TrendUp || struct15m == TrendUp || momBull
	}
}

func profileConfirmsShort(prof RiskProfile, trend1h, struct15m string, momBull, momBear bool) bool {
	switch prof.ID {
	case ProfileAggressive:
		return true
	case ProfileConservative:
		return trend1h == TrendDown && struct15m == TrendDown && momBear
	default:
		if struct15m == TrendUp || momBull {
			return false
		}
		return trend1h == TrendDown || struct15m == TrendDown || momBear
	}
}
