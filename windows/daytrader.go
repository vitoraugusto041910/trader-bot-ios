package main

import (
	"fmt"
	"math"
	"time"
)

const (
	xauMaxSpreadPct     = 0.035
	xauRolloverStartMin = 21*60 + 50
	xauRolloverEndMin   = 22*60 + 15
)

func longRSIChase(prof RiskProfile) float64 {
	switch prof.ID {
	case ProfileAggressive:
		return 68
	case ProfileConservative:
		return 64
	default:
		return 66
	}
}

func shortRSIChase(prof RiskProfile) float64 {
	switch prof.ID {
	case ProfileAggressive:
		return 32
	case ProfileConservative:
		return 36
	default:
		return 34
	}
}

func emaStretchATR(prof RiskProfile) float64 {
	if prof.ID == ProfileAggressive {
		return 1.8
	}
	return 1.5
}

func deadVolumeFloor(prof RiskProfile) float64 {
	if prof.ID == ProfileAggressive {
		return 0.45
	}
	return 0.55
}

func breakoutVolumeFloor(prof RiskProfile) float64 {
	if prof.ID == ProfileAggressive {
		return 0.85
	}
	return 1.0
}

func stretchedAboveEMA(price, ema, atr float64, prof RiskProfile) bool {
	return atr > 0 && ema > 0 && price > ema && (price-ema) > emaStretchATR(prof)*atr
}

func stretchedBelowEMA(price, ema, atr float64, prof RiskProfile) bool {
	return atr > 0 && ema > 0 && price < ema && (ema-price) > emaStretchATR(prof)*atr
}

func longChaseReason(prof RiskProfile, rsi, price, ema21, atr float64) string {
	if rsi >= longRSIChase(prof) {
		return fmt.Sprintf("Topo esticado (RSI %.0f) — aguardando pullback na EMA21", rsi)
	}
	if stretchedAboveEMA(price, ema21, atr, prof) {
		return fmt.Sprintf("Topo esticado acima da EMA21 (RSI %.0f) — aguardando pullback", rsi)
	}
	return ""
}

func shortChaseReason(prof RiskProfile, rsi, price, ema21, atr float64) string {
	if rsi <= shortRSIChase(prof) {
		return fmt.Sprintf("Fundo esticado (RSI %.0f) — aguardando repique na EMA21", rsi)
	}
	if stretchedBelowEMA(price, ema21, atr, prof) {
		return fmt.Sprintf("Fundo esticado abaixo da EMA21 (RSI %.0f) — aguardando repique", rsi)
	}
	return ""
}

func inXAURollover(now int64) bool {
	t := time.Unix(now, 0).UTC()
	mins := t.Hour()*60 + t.Minute()
	return mins >= xauRolloverStartMin && mins <= xauRolloverEndMin
}

func liquidityBlockReason(prof RiskProfile, spreadPct float64, spreadKnown bool, volRatio float64, now int64, forex bool) string {
	if forex && inXAURollover(now) {
		return "Rollover NY (18:50–19:15 BRT) — sem novas entradas em XAUUSD"
	}
	limit := prof.MaxSpreadPct
	if forex {
		limit = xauMaxSpreadPct
	}
	if spreadKnown && spreadPct >= limit {
		return fmt.Sprintf("Spread alto (%.2f%%) — aguardando liquidez", spreadPct)
	}
	if volRatio > 0 && volRatio < deadVolumeFloor(prof) {
		return fmt.Sprintf("Volume morto (%.1fx) — aguardando liquidez", volRatio)
	}
	return ""
}

func calcVWAP(candles []Candle) float64 {
	var pv, vol float64
	start := 0
	if len(candles) > 32 {
		start = len(candles) - 32
	}
	for i := start; i < len(candles); i++ {
		typical := (candles[i].High + candles[i].Low + candles[i].Close) / 3
		v := candles[i].Volume
		if v <= 0 {
			v = 1
		}
		pv += typical * v
		vol += v
	}
	if vol <= 0 {
		return 0
	}
	return pv / vol
}

func nearAnchor(price, anchor, atr float64) bool {
	if price <= 0 || anchor <= 0 {
		return false
	}
	band := price * 0.0012
	if atr > 0 {
		band = math.Max(band, 0.45*atr)
	}
	return math.Abs(price-anchor) <= band
}

func recentSwingLow(c5, c15 []Candle) float64 {
	low := 0.0
	take := func(c []Candle, n int) {
		if len(c) == 0 {
			return
		}
		if n > len(c) {
			n = len(c)
		}
		for i := len(c) - n; i < len(c); i++ {
			if c[i].Low > 0 && (low == 0 || c[i].Low < low) {
				low = c[i].Low
			}
		}
	}
	take(c15, 8)
	take(c5, 12)
	return low
}

func recentSwingHigh(c5, c15 []Candle) float64 {
	high := 0.0
	take := func(c []Candle, n int) {
		if len(c) == 0 {
			return
		}
		if n > len(c) {
			n = len(c)
		}
		for i := len(c) - n; i < len(c); i++ {
			if c[i].High > high {
				high = c[i].High
			}
		}
	}
	take(c15, 8)
	take(c5, 12)
	return high
}

func intradayStopPct(side string, price, atr float64, c5, c15 []Candle) float64 {
	if price <= 0 || atr <= 0 {
		return 0
	}
	dist := 1.2 * atr
	if side == SideShort {
		if swing := recentSwingHigh(c5, c15); swing > price {
			dist = (swing - price) + 0.15*atr
		}
	} else if swing := recentSwingLow(c5, c15); swing > 0 && swing < price {
		dist = (price - swing) + 0.15*atr
	}
	dist = clampF(dist, 0.9*atr, 1.8*atr)
	return round2(dist / price * 100)
}

func pullbackLongSetup(struct15m string, price, ema9, ema21, vwap, rsi, atr float64, momBull bool, last5 Candle) (bool, string, int) {
	if struct15m != TrendUp || rsi < 42 || rsi > 63 {
		return false, "", 0
	}
	label := ""
	boost := 0
	if nearAnchor(price, ema21, atr) {
		label, boost = "Pullback EMA21", 16
	} else if nearAnchor(price, ema9, atr) {
		label, boost = "Pullback EMA9", 14
	} else if nearAnchor(price, vwap, atr) {
		label, boost = "Pullback VWAP", 12
	}
	if label == "" {
		return false, "", 0
	}
	reject := last5.Close > last5.Open && last5.Low <= math.Max(ema21, ema9)
	if !momBull && !reject {
		return false, "", 0
	}
	return true, label, boost
}

func pullbackShortSetup(struct15m string, price, ema9, ema21, vwap, rsi, atr float64, momBear bool, last5 Candle) (bool, string, int) {
	if struct15m != TrendDown || rsi < 37 || rsi > 58 {
		return false, "", 0
	}
	label := ""
	boost := 0
	if nearAnchor(price, ema21, atr) {
		label, boost = "Pullback EMA21", 16
	} else if nearAnchor(price, ema9, atr) {
		label, boost = "Pullback EMA9", 14
	} else if nearAnchor(price, vwap, atr) {
		label, boost = "Pullback VWAP", 12
	}
	if label == "" {
		return false, "", 0
	}
	reject := last5.Close < last5.Open && last5.High >= math.Min(ema21, ema9)
	if !momBear && !reject {
		return false, "", 0
	}
	return true, label, boost
}

func earlyBreakoutLong(prof RiskProfile, c5, c15 []Candle, rsi, vol float64) bool {
	if rsi >= 65 || vol < breakoutVolumeFloor(prof) || len(c15) < 8 {
		return false
	}
	hi := c15[len(c15)-8].High
	for i := len(c15) - 8; i < len(c15)-1; i++ {
		if c15[i].High > hi {
			hi = c15[i].High
		}
	}
	last := c15[len(c15)-1]
	if len(c5) > 0 && c5[len(c5)-1].Close > last.Close {
		last = c5[len(c5)-1]
	}
	return last.Close > hi && last.Close > last.Open
}

func earlyBreakoutShort(prof RiskProfile, c5, c15 []Candle, rsi, vol float64) bool {
	if rsi <= 35 || vol < breakoutVolumeFloor(prof) || len(c15) < 8 {
		return false
	}
	lo := c15[len(c15)-8].Low
	for i := len(c15) - 8; i < len(c15)-1; i++ {
		if c15[i].Low < lo {
			lo = c15[i].Low
		}
	}
	last := c15[len(c15)-1]
	if len(c5) > 0 && c5[len(c5)-1].Close < last.Close {
		last = c5[len(c5)-1]
	}
	return last.Close < lo && last.Close < last.Open
}
