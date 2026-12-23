package main

import (
	"fmt"
	"math"
)

const (
	breakevenTriggerFrac = 0.38
	profitTrailTrigger   = 0.60
	profitLockFrac       = 0.60
	reversalLockFrac     = 0.75
)

func positionTPDistance(pos Position) float64 {
	if pos.EntryPrice <= 0 {
		return 0
	}
	if pos.TakeProfit > 0 {
		return math.Abs(pos.TakeProfit - pos.EntryPrice)
	}
	risk := 0.0
	if pos.StopLoss > 0 && !pos.BreakevenLocked {
		risk = math.Abs(pos.EntryPrice - pos.StopLoss)
	}
	if risk > 0 {
		return risk * 2
	}
	if pos.TrailActPct > 0 {
		return pos.EntryPrice * pos.TrailActPct / 100.0 * 2
	}
	return 0
}

func breakevenBuffer(pos Position) float64 {
	if pos.IsForex() {
		return pos.EntryPrice * 0.0004
	}
	return pos.EntryPrice * 0.0012
}

func favorablePeakMove(pos Position) float64 {
	if pos.EntryPrice <= 0 || pos.PeakPrice <= 0 {
		return 0
	}
	if pos.NormalizedSide() == SideShort {
		return pos.EntryPrice - pos.PeakPrice
	}
	return pos.PeakPrice - pos.EntryPrice
}

func tightenStop(pos *Position, candidate float64) bool {
	if candidate <= 0 {
		return false
	}
	if pos.NormalizedSide() == SideShort {
		if pos.StopLoss <= 0 || candidate < pos.StopLoss {
			pos.StopLoss = candidate
			return true
		}
		return false
	}
	if candidate > pos.StopLoss {
		pos.StopLoss = candidate
		return true
	}
	return false
}

func lockedStopPrice(pos Position, lockMove float64) float64 {
	if pos.NormalizedSide() == SideShort {
		return pos.EntryPrice - lockMove
	}
	return pos.EntryPrice + lockMove
}

// applyProfitLock moves the stop to breakeven and then trails locked profit.
// Returns a Portuguese feed message when the stop first changes stage.
func applyProfitLock(pos *Position, pattern string, support, resistance float64) string {
	if pos == nil || pos.EntryPrice <= 0 {
		return ""
	}
	tpDist := positionTPDistance(*pos)
	peakMove := favorablePeakMove(*pos)
	if tpDist <= 0 || peakMove <= 0 {
		return ""
	}
	progress := peakMove / tpDist
	msg := ""

	if !pos.BreakevenLocked && progress+1e-9 >= breakevenTriggerFrac {
		buf := breakevenBuffer(*pos)
		if tightenStop(pos, lockedStopPrice(*pos, buf)) || stopAlreadyBeyondBreakeven(*pos) {
			pos.BreakevenLocked = true
			pos.TrailingActive = true
			msg = "🔒 Stop movido para breakeven"
		}
	}

	nearOpposite := false
	px := pos.CurrentPrice
	if px <= 0 {
		px = pos.PeakPrice
	}
	if pos.NormalizedSide() == SideShort && support > 0 && px > 0 {
		nearOpposite = (px-support)/px*100 <= 0.35
	}
	if pos.NormalizedSide() != SideShort && resistance > 0 && px > 0 {
		nearOpposite = (resistance-px)/px*100 <= 0.35
	}

	lockFrac := 0.0
	if progress+1e-9 >= profitTrailTrigger || (nearOpposite && progress+1e-9 >= breakevenTriggerFrac) {
		lockFrac = profitLockFrac
	}
	if peakMove > 0 && opposingReversal(*pos, pattern) {
		if reversalLockFrac > lockFrac {
			lockFrac = reversalLockFrac
		}
	}
	if lockFrac > 0 {
		want := lockedStopPrice(*pos, peakMove*lockFrac)
		moved := tightenStop(pos, want)
		pos.TrailingActive = true
		if moved && !pos.ProfitTrailLocked {
			pos.ProfitTrailLocked = true
			msg = fmt.Sprintf("🔒 Trailing de lucro · stop travando %.0f%% do pico", lockFrac*100)
		} else if moved && msg == "" {
			msg = fmt.Sprintf("🔒 Trailing de lucro · stop travando %.0f%% do pico", lockFrac*100)
		}
	}
	return msg
}

func stopAlreadyBeyondBreakeven(pos Position) bool {
	buf := breakevenBuffer(pos)
	if pos.NormalizedSide() == SideShort {
		return pos.StopLoss > 0 && pos.StopLoss <= pos.EntryPrice-buf
	}
	return pos.StopLoss >= pos.EntryPrice+buf
}

func opposingReversal(pos Position, pattern string) bool {
	if favorablePeakMove(pos) <= 0 {
		return false
	}
	if pos.NormalizedSide() == SideShort {
		return pattern == PatternEngulfBull || pattern == PatternBreakout || pattern == PatternRejectSupp
	}
	return pattern == PatternEngulfBear || pattern == PatternExhaustion || pattern == PatternRejectRes || pattern == PatternBreakdown
}
