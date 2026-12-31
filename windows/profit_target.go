package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// v3.6.0: limitador de ganhos — meta diária em USD.
var profitNow = time.Now

const profitExitReason = "META DIÁRIA"

func localDayKey(t time.Time) string {
	return t.In(time.Local).Format("2006-01-02")
}

func (e *Engine) profitLockedLocked(now time.Time) bool {
	today := localDayKey(now)
	return e.profitLockDay == today && e.profitResumeDay != today
}

func (e *Engine) refreshProfitDayLocked(now time.Time) {
	today := localDayKey(now)
	if e.profitLockDay != "" && e.profitLockDay != today {
		e.profitLockDay = ""
		e.profitHitPnL = 0
	}
	if e.profitResumeDay != "" && e.profitResumeDay != today {
		e.profitResumeDay = ""
	}
	if e.profitPeakDay != "" && e.profitPeakDay != today {
		e.profitPeakDay = ""
		e.profitPeakUSD = 0
		e.profitFloorUSD = 0
	}
	if e.profitTrailDay != "" && e.profitTrailDay != today {
		e.profitTrailDay = ""
		e.profitFloorUSD = 0
	}
}

func boolPtr(v bool) *bool { return &v }

func profitFloor(target, peak float64) float64 {
	floor := target
	if peak > target {
		floor = target + 0.70*(peak-target)
	}
	if floor < target {
		return target
	}
	return floor
}

func (e *Engine) trendAgainstLocked(pos Position) bool {
	ps := e.pairs[pos.Symbol]
	if ps == nil || ps.Analysis == nil {
		return false
	}
	an := ps.Analysis
	if an.ShouldSell {
		return true
	}
	switch an.Verdict {
	case "VENDER", "FECHAR", "EVITAR":
		return true
	}
	if pos.NormalizedSide() == SideShort {
		return an.Trend1h == TrendUp || an.Structure15m == TrendUp
	}
	return an.Trend1h == TrendDown || an.Structure15m == TrendDown
}

func (e *Engine) trendFavorableLocked(pos Position) bool {
	ps := e.pairs[pos.Symbol]
	if ps == nil || ps.Analysis == nil {
		return false
	}
	if e.trendAgainstLocked(pos) {
		return false
	}
	an := ps.Analysis
	if pos.NormalizedSide() == SideShort {
		return an.Trend1h == TrendDown || an.Structure15m == TrendDown
	}
	return an.Trend1h == TrendUp || an.Structure15m == TrendUp
}

func (e *Engine) anyTrendAgainstLocked() bool {
	for _, pos := range e.positions {
		if e.trendAgainstLocked(pos) {
			return true
		}
	}
	return false
}

func (e *Engine) allTrendsFavorableLocked() bool {
	if len(e.positions) == 0 {
		return false
	}
	for _, pos := range e.positions {
		if !e.trendFavorableLocked(pos) {
			return false
		}
	}
	return true
}

func (e *Engine) dailyPnLLocked(now time.Time) (realized, unrealized, total float64) {
	if e.realModeLocked() {
		pnl := e.realPnLLocked()
		return pnl, 0, pnl
	}
	today := localDayKey(now)
	for _, tr := range e.trades {
		if tr.ClosedAt > 0 && localDayKey(time.Unix(tr.ClosedAt, 0)) == today {
			realized += tr.PnLUSD
		}
	}
	for _, pos := range e.positions {
		unrealized += pos.UnrealizedUSD
	}
	return realized, unrealized, realized + unrealized
}

func profitBanner(pnl, target float64) string {
	return fmt.Sprintf("Meta diária batida (+$%.2f / $%.2f) — Bot pausado", pnl, target)
}

// enforceProfitTarget fecha as posições e pausa o bot quando o PnL do dia atinge a meta.
func (e *Engine) enforceProfitTarget() {
	e.refreshRealBalance(false)
	now := profitNow()
	e.mu.Lock()
	e.refreshProfitDayLocked(now)
	target := e.dailyProfitTarget
	if target <= 0 || e.profitResumeDay == localDayKey(now) || e.profitClosing {
		e.mu.Unlock()
		return
	}
	_, _, total := e.dailyPnLLocked(now)
	today := localDayKey(now)
	if e.profitPeakDay != today {
		e.profitPeakDay = today
		e.profitPeakUSD = total
	} else if total > e.profitPeakUSD {
		e.profitPeakUSD = total
	}
	already := e.profitLockedLocked(now)
	reason := profitExitReason
	if e.profitSmart {
		near := target * 0.90
		pullback := target * 0.04
		open := len(e.positions) > 0
		if !already && open && total+1e-9 >= near && total+1e-9 < target {
			if e.anyTrendAgainstLocked() || (e.profitPeakUSD+1e-9 >= near && e.profitPeakUSD-total+1e-9 >= pullback) {
				reason = "META INTELIGENTE (PROTEÇÃO)"
			} else {
				e.saveStateLocked()
				e.mu.Unlock()
				return
			}
		} else if total+1e-9 >= target || e.profitTrailDay == today {
			e.profitTrailDay = today
			e.profitFloorUSD = profitFloor(target, e.profitPeakUSD)
			floorHit := total+1e-9 < target || (e.profitPeakUSD > target+1e-9 && total <= e.profitFloorUSD+1e-9)
			if open && e.allTrendsFavorableLocked() && !floorHit && total+1e-9 >= target {
				e.banner = BannerState{
					Kind: "buy",
					Text: fmt.Sprintf("Trailing da meta ativo · Piso garantido: +$%.2f", e.profitFloorUSD),
					TS:   nowUnix(),
				}
				e.saveStateLocked()
				e.mu.Unlock()
				return
			}
			if open {
				reason = "META INTELIGENTE (TRAILING)"
			}
		} else {
			e.mu.Unlock()
			return
		}
	} else if total+1e-9 < target {
		e.mu.Unlock()
		return
	}
	ids := make([]string, 0, len(e.positions))
	spots := map[string]float64{}
	for _, pos := range e.positions {
		ids = append(ids, pos.ID)
		px := pos.CurrentPrice
		if px <= 0 {
			px = pos.EntryPrice
		}
		spots[pos.ID] = px
	}
	e.profitClosing = true
	e.profitLockDay = localDayKey(now)
	e.running = false
	e.activeStage = "Idle"
	e.mu.Unlock()

	for _, id := range ids {
		_, _ = e.executeClose(id, reason, spots[id])
	}

	e.mu.Lock()
	_, _, lockedPnL := e.dailyPnLLocked(profitNow())
	if lockedPnL < total {
		lockedPnL = total
	}
	e.profitHitPnL = lockedPnL
	e.banner = BannerState{Kind: "buy", Text: profitBanner(lockedPnL, target), TS: nowUnix()}
	e.pushFeedLocked("META", "DIA", profitBanner(lockedPnL, target), fmt.Sprintf("+$%.2f", lockedPnL), "green")
	notify := !already && e.profitNotifyDay != localDayKey(now)
	if notify {
		e.profitNotifyDay = localDayKey(now)
	}
	e.profitClosing = false
	e.saveStateLocked()
	e.mu.Unlock()

	if notify {
		notifyDailyProfitTarget(target, lockedPnL)
	}
}

// enforceDailyLossLimit also applies the existing MEXC daily-loss percentage
// to PAPER so Super arriscado cannot keep opening positions after its daily cap.
func (e *Engine) enforceDailyLossLimit() {
	e.mu.Lock()
	if e.realModeLocked() || normalizeProfile(e.profile) != ProfileSuperRisk {
		e.mu.Unlock()
		return
	}
	limitPct := normalizeMEXCConfig(e.mexcCfg).MaxDailyLossPct
	base := e.startingUSD
	if base <= 0 || limitPct <= 0 {
		e.mu.Unlock()
		return
	}
	_, _, pnl := e.dailyPnLLocked(profitNow())
	limitUSD := base * limitPct / 100
	if pnl > -limitUSD {
		e.mu.Unlock()
		return
	}
	ids := make([]string, 0, len(e.positions))
	spots := make(map[string]float64, len(e.positions))
	for _, pos := range e.positions {
		ids = append(ids, pos.ID)
		spots[pos.ID] = pos.CurrentPrice
	}
	e.running = false
	e.mu.Unlock()
	for _, id := range ids {
		_, _ = e.executeClose(id, "LIMITE DE PERDA DIÁRIA", spots[id])
	}
	e.mu.Lock()
	e.banner = BannerState{Kind: "stop", Text: fmt.Sprintf("Limite de perda diária atingido (%.1f%%) · bot pausado", limitPct), TS: nowUnix()}
	e.pushFeedLocked("RISK", "DIA", "Limite de perda diária atingido", fmt.Sprintf("-%.1f%%", limitPct), "red")
	e.saveStateLocked()
	e.mu.Unlock()
}

func (e *Engine) SetDailyProfitTarget(usd float64) error {
	if usd < 0 {
		return fmt.Errorf("a meta diária não pode ser negativa")
	}
	if usd > 1000000 {
		return fmt.Errorf("a meta diária deve ficar até $1.000.000")
	}
	e.mu.Lock()
	_, _, pnl := e.dailyPnLLocked(profitNow())
	e.dailyProfitTarget = usd
	// Uma meta nova, acima do PnL de hoje, volta a valer mesmo depois de Retomar hoje.
	if usd > pnl+1e-9 {
		e.profitResumeDay = ""
		e.profitLockDay = ""
	}
	e.saveStateLocked()
	e.mu.Unlock()
	if usd > 0 {
		e.enforceProfitTarget()
	}
	return nil
}

func (e *Engine) SetDailyProfitSmart(on bool) {
	e.mu.Lock()
	e.profitSmart = on
	e.saveStateLocked()
	e.mu.Unlock()
}

func (e *Engine) ResumeProfitTargetToday() {
	e.mu.Lock()
	today := localDayKey(profitNow())
	e.profitResumeDay = today
	e.profitLockDay = ""
	e.profitTrailDay = ""
	e.profitFloorUSD = 0
	e.profitPeakUSD = 0
	e.profitPeakDay = ""
	e.running = true
	e.banner = BannerState{
		Kind: "scan",
		Text: "Meta batida · Retomado manualmente hoje",
		TS:   nowUnix(),
	}
	e.pushFeedLocked("META", "DIA", "Retomada manual do limitador de ganhos", "LIVE", "blue")
	e.saveStateLocked()
	e.mu.Unlock()
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

func (e *Engine) profitStatusLocked() (target, pnl float64, locked bool) {
	now := profitNow()
	today := localDayKey(now)
	_, _, pnl = e.dailyPnLLocked(now)
	locked = e.profitLockDay == today && e.profitResumeDay != today
	return e.dailyProfitTarget, pnl, locked
}

func registerProfitRoutes(mux *http.ServeMux, desk *Desk) {
	mux.HandleFunc("/api/profit-target", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Target *float64 `json:"daily_profit_target_usd"`
			Smart  *bool    `json:"daily_profit_smart_trailing"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Target == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "informe daily_profit_target_usd"})
			return
		}
		if body.Smart != nil {
			desk.SetDailyProfitSmart(*body.Smart)
		}
		if err := desk.SetDailyProfitTarget(*body.Target); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})
	mux.HandleFunc("/api/profit-target/resume", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		desk.ResumeProfitTargetToday()
		writeJSON(w, http.StatusOK, desk.Status())
	})
}
