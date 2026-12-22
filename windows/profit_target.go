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
}

func (e *Engine) dailyPnLLocked(now time.Time) (realized, unrealized, total float64) {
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
	now := profitNow()
	e.mu.Lock()
	e.refreshProfitDayLocked(now)
	target := e.dailyProfitTarget
	if target <= 0 || e.profitResumeDay == localDayKey(now) || e.profitClosing {
		e.mu.Unlock()
		return
	}
	_, _, total := e.dailyPnLLocked(now)
	already := e.profitLockedLocked(now)
	if total+1e-9 < target {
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
		_, _ = e.executeClose(id, profitExitReason, spots[id])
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

func (e *Engine) SetDailyProfitTarget(usd float64) error {
	if usd < 0 {
		return fmt.Errorf("a meta diária não pode ser negativa")
	}
	if usd > 1000000 {
		return fmt.Errorf("a meta diária deve ficar até $1.000.000")
	}
	e.mu.Lock()
	e.dailyProfitTarget = usd
	e.saveStateLocked()
	e.mu.Unlock()
	if usd > 0 {
		e.enforceProfitTarget()
	}
	return nil
}

func (e *Engine) ResumeProfitTargetToday() {
	e.mu.Lock()
	today := localDayKey(profitNow())
	e.profitResumeDay = today
	e.profitLockDay = ""
	e.running = true
	e.banner = BannerState{
		Kind: "scan",
		Text: "Limitador liberado para hoje · o bot voltou a operar",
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

func registerProfitRoutes(mux *http.ServeMux, engine *Engine) {
	mux.HandleFunc("/api/profit-target", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Target *float64 `json:"daily_profit_target_usd"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Target == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "informe daily_profit_target_usd"})
			return
		}
		if err := engine.SetDailyProfitTarget(*body.Target); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, engine.Status())
	})
	mux.HandleFunc("/api/profit-target/resume", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		engine.ResumeProfitTargetToday()
		writeJSON(w, http.StatusOK, engine.Status())
	})
}
