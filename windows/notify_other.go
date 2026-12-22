//go:build !windows

package main

func notifyDailyProfitTarget(target, pnl float64) {
	_ = target
	_ = pnl
}
