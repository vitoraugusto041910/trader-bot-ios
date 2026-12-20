package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

var allProfileIDs = []string{ProfileConservative, ProfileMedium, ProfileAggressive}

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestProfileTable(t *testing.T) {
	type row struct {
		size             float64
		maxOpen          int
		sp1h, spShort    float64
		snLb             int
		snVol            float64
		strict           bool
		solRet           float64
		snSL, snTA, snTD float64
		bRSI, bSL        float64
		bHold            int
		fLb              int
		fVol, fRSI       float64
		fSL, fTP         float64
		fTA, fTD         float64
		fHold            int
	}
	want := map[string]row{
		ProfileConservative: {15, 1, 0.25, 0.20, 20, 1.8, true, -1.0, 3.5, 3.0, 2.0, 22, 1.2, 720, 10, 1.8, 22, 1.0, 1.5, 0.9, 0.45, 20},
		ProfileMedium:       {20, 2, 0.30, 0.25, 20, 1.6, false, -2.0, 4.5, 4.0, 3.0, 25, 1.5, 720, 10, 1.5, 25, 1.2, 1.8, 1.1, 0.55, 30},
		ProfileAggressive:   {30, 3, 0.35, 0.30, 12, 1.3, false, -3.5, 6.0, 5.0, 3.5, 30, 2.2, 960, 6, 1.25, 30, 1.6, 2.6, 1.5, 0.75, 45},
	}
	for id, w := range want {
		p := profileFor(id)
		got := row{p.SizePct, p.MaxOpen, p.Spread1hPct, p.SpreadShortPct, p.SniperLookback, p.SniperVolMult, p.SolStrict, p.SolRet4h,
			p.SniperSL, p.SniperTrailAct, p.SniperTrailDist, p.BounceRSI, p.BounceSL, p.BounceMaxHold, p.FastLookback, p.FastVolMult, p.FastRSI,
			p.FastSL, p.FastTP, p.FastTrailAct, p.FastTrailDist, p.FastMaxHold}
		if got != w {
			t.Errorf("%s: got %+v want %+v", id, got, w)
		}
	}
	if normalizeProfile("") != "medium" || normalizeProfile("bogus") != "medium" || normalizeProfile("aggressive") != "aggressive" {
		t.Fatal("normalizeProfile")
	}
	if validProfile("") || validProfile("x") || !validProfile("conservative") {
		t.Fatal("validProfile")
	}
	if profileFor("medium").summary() != "Mediano · mão 20% · máx 2 pos · spread ≤0.30%/0.25%" {
		t.Fatalf("summary: %s", profileFor("medium").summary())
	}
}

func TestProfileSizing(t *testing.T) {
	cases := []struct {
		id           string
		equity, cash float64
		want         float64
	}{
		{ProfileConservative, 100, 100, 15},
		{ProfileMedium, 100, 100, 20},
		{ProfileAggressive, 100, 100, 30},
		{ProfileMedium, 150, 150, 30},
		{ProfileConservative, 20, 20, 5},
		{ProfileAggressive, 100, 12, 12 - SolanaFeeUSD},
	}
	for _, c := range cases {
		got := positionSizeUSD(c.equity, c.cash, profileFor(c.id))
		if !approx(got, c.want) {
			t.Errorf("%s eq %.2f cash %.2f: got %.4f want %.4f", c.id, c.equity, c.cash, got, c.want)
		}
	}
}

func TestProfileStateMigration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	_ = os.WriteFile(path, []byte(`{"cash_usd":80,"starting_usd":100,"universe":"all","mode":"fast","positions":[{"id":"p1","symbol":"WIF","stop_loss":1.0,"strategy":"Rápido 1m"}],"version":2}`), 0o644)
	e := &Engine{market: NewMarketClient(), statePath: path, mode: "dual", universe: "all", profile: DefaultProfile, pairs: map[string]*PairSnapshot{}}
	e.loadState()
	if e.profile != "medium" || e.mode != "fast" || len(e.positions) != 1 {
		t.Fatalf("migration: profile=%s mode=%s pos=%d", e.profile, e.mode, len(e.positions))
	}
	if err := e.SetProfile("aggressive"); err != nil {
		t.Fatal(err)
	}
	if e.positions[0].StopLoss != 1.0 || e.positions[0].Strategy != "Rápido 1m" {
		t.Fatal("switching profile must not touch open positions")
	}
	if err := e.SetProfile("yolo"); err == nil {
		t.Fatal("invalid profile accepted")
	}
	data, _ := os.ReadFile(path)
	var ps PersistedState
	_ = json.Unmarshal(data, &ps)
	if ps.Profile != "aggressive" {
		t.Fatalf("profile not persisted: %s", ps.Profile)
	}
	e2 := &Engine{statePath: path, profile: DefaultProfile, pairs: map[string]*PairSnapshot{}}
	e2.loadState()
	if e2.profile != "aggressive" || e2.Status().Profile != "aggressive" {
		t.Fatalf("reload profile: %s", e2.profile)
	}
}

func solSeries(last, ret4h float64) []Candle {
	var c []Candle
	px := last * 1.03
	for i := 0; i < 25; i++ {
		c = append(c, mk(int64(i)*3600, px, px*1.001, px*0.999, px, 100))
	}
	base := last / (1 + ret4h/100)
	c[len(c)-5] = mk(c[len(c)-5].TS, base, base, base, base, 100)
	c[len(c)-1] = mk(c[len(c)-1].TS, last, last, last, last, 100)
	return c
}

func TestProfileSolGate(t *testing.T) {
	s := solSeries(100, -1.5)
	cons, _ := evaluateSolTrendGateP(s, profileFor(ProfileConservative))
	med, _ := evaluateSolTrendGateP(s, profileFor(ProfileMedium))
	agg, _ := evaluateSolTrendGateP(s, profileFor(ProfileAggressive))
	t.Logf("gate -1.5%%: cons=%v med=%v agg=%v", cons, med, agg)
	if cons || !med || !agg {
		t.Fatalf("gate -1.5%%: cons=%v med=%v agg=%v", cons, med, agg)
	}
	s = solSeries(100, -3.0)
	cons, _ = evaluateSolTrendGateP(s, profileFor(ProfileConservative))
	med, _ = evaluateSolTrendGateP(s, profileFor(ProfileMedium))
	agg, _ = evaluateSolTrendGateP(s, profileFor(ProfileAggressive))
	if cons || med || !agg {
		t.Fatalf("gate -3.0%%: cons=%v med=%v agg=%v", cons, med, agg)
	}
	s = solSeries(100, -4.0)
	for _, id := range allProfileIDs {
		if ok, _ := evaluateSolTrendGateP(s, profileFor(id)); ok {
			t.Fatalf("gate -4%% should block %s", id)
		}
	}
	a, _ := evaluateSolTrendGate(s)
	b, _ := evaluateSolTrendGateP(s, profileFor(ProfileMedium))
	if a != b {
		t.Fatal("wrapper mismatch")
	}
}

func sniperSeries(vol float64, breakHigh13to20 bool) []Candle {
	var c []Candle
	for i := 0; i < 30; i++ {
		c = append(c, mk(int64(i)*3600, 1.0, 1.01, 0.99, 1.0, 1000))
	}
	if breakHigh13to20 {
		for i := len(c) - 20; i <= len(c)-14; i++ {
			c[i].High = 1.08
		}
	}
	c = append(c, mk(30*3600, 1.0, 1.06, 1.0, 1.05, vol))
	return c
}

func TestProfileSniper(t *testing.T) {
	c := sniperSeries(1450, false)
	if evaluateMemeSniper1hP(c, true, profileFor(ProfileConservative)).ShouldBuy || evaluateMemeSniper1hP(c, true, profileFor(ProfileMedium)).ShouldBuy {
		t.Fatal("1.45x vol should not trigger cons/med")
	}
	if !evaluateMemeSniper1hP(c, true, profileFor(ProfileAggressive)).ShouldBuy {
		t.Fatal("1.45x vol should trigger aggressive")
	}
	c = sniperSeries(1700, false)
	if evaluateMemeSniper1hP(c, true, profileFor(ProfileConservative)).ShouldBuy || !evaluateMemeSniper1hP(c, true, profileFor(ProfileMedium)).ShouldBuy {
		t.Fatal("1.7x vol thresholds")
	}
	c = sniperSeries(1900, false)
	for _, id := range allProfileIDs {
		if !evaluateMemeSniper1hP(c, true, profileFor(id)).ShouldBuy {
			t.Fatalf("1.9x should trigger %s", id)
		}
	}
	c = sniperSeries(2500, true)
	if evaluateMemeSniper1hP(c, true, profileFor(ProfileMedium)).ShouldBuy || evaluateMemeSniper1hP(c, true, profileFor(ProfileConservative)).ShouldBuy {
		t.Fatal("lookback 20 should block")
	}
	if !evaluateMemeSniper1hP(c, true, profileFor(ProfileAggressive)).ShouldBuy {
		t.Fatal("lookback 12 should trigger aggressive")
	}
	exits := map[string][3]float64{ProfileConservative: {3.5, 3.0, 2.0}, ProfileMedium: {4.5, 4.0, 3.0}, ProfileAggressive: {6.0, 5.0, 3.5}}
	for id, x := range exits {
		ev := evaluateMemeSniper1hP(nil, true, profileFor(id))
		if ev.SLPct != x[0] || ev.TrailActPct != x[1] || ev.TrailDistPct != x[2] || ev.MaxHoldMin != 2880 || ev.TPPct != 0 {
			t.Fatalf("%s sniper exits %+v", id, ev)
		}
	}
}

func bounceSeries(drop float64) []Candle {
	var c []Candle
	px := 1.0
	for i := 0; i < 40; i++ {
		c = append(c, mk(int64(i)*900, px, px*1.002, px*0.998, px, 100))
		px *= 0.999
	}
	last := c[len(c)-1].Close
	c = append(c, mk(40*900, last, last, last*(1-drop), last*(1-drop*0.9), 300))
	low := last * (1 - drop*0.9)
	c = append(c, mk(41*900, low, low*1.02, low*0.999, low*1.015, 200))
	return c
}

// zigBounce: oscillating history (RSI not pinned at 0), two red drops, then a green reversal touching the lower BB.
func zigBounce(d float64) []Candle {
	var c []Candle
	px := 1.0
	for i := 0; i < 40; i++ {
		nx := px * 1.003
		if i%2 == 1 {
			nx = px * 0.997
		}
		c = append(c, mk(int64(i)*900, px, math.Max(px, nx)*1.001, math.Min(px, nx)*0.999, nx, 100))
		px = nx
	}
	mid := px * (1 - d)
	c = append(c, mk(40*900, px, px, mid*0.999, mid, 150))
	low := mid * (1 - d)
	c = append(c, mk(41*900, mid, mid, low*0.999, low, 150))
	c = append(c, mk(42*900, low, low*1.02, low*0.999, low*1.012, 200))
	return c
}

func TestProfileBounce(t *testing.T) {
	deep := bounceSeries(0.05)
	for _, id := range allProfileIDs {
		if !evaluateBounce15mP(deep, profileFor(id)).ShouldBuy {
			t.Fatalf("deep bounce should trigger %s: %s", id, evaluateBounce15mP(deep, profileFor(id)).Reason)
		}
	}
	found, foundCons := false, false
	for d := 0.004; d < 0.05; d += 0.0005 {
		c := zigBounce(d)
		m := evaluateBounce15mP(c, profileFor(ProfileMedium))
		k := evaluateBounce15mP(c, profileFor(ProfileConservative))
		if m.ShouldBuy && !k.ShouldBuy {
			foundCons = true
		}
	}
	if !foundCons {
		t.Fatal("no RSI 22..25 bounce case (medium buys, conservative does not)")
	}
	for d := 0.004; d < 0.05; d += 0.0005 {
		c := zigBounce(d)
		m := evaluateBounce15mP(c, profileFor(ProfileMedium))
		a := evaluateBounce15mP(c, profileFor(ProfileAggressive))
		if a.ShouldBuy && !m.ShouldBuy {
			found = true
			if evaluateBounce15mP(c, profileFor(ProfileConservative)).ShouldBuy {
				t.Fatal("conservative bought where medium did not")
			}
			break
		}
	}
	if !found {
		t.Fatal("no RSI 25..30 bounce case found")
	}
	exits := map[string][2]float64{ProfileConservative: {1.2, 720}, ProfileMedium: {1.5, 720}, ProfileAggressive: {2.2, 960}}
	for id, x := range exits {
		ev := evaluateBounce15mP(nil, profileFor(id))
		if ev.SLPct != x[0] || float64(ev.MaxHoldMin) != x[1] || ev.TPPct != 0 {
			t.Fatalf("%s bounce exits %+v", id, ev)
		}
	}
}

func TestProfileFast(t *testing.T) {
	c := flat1m(30)
	c = append(c, mk(30*60, 1.0, 1.012, 1.0, 1.010, 135))
	if evaluateFast1mP(c, profileFor(ProfileMedium)).ShouldBuy || evaluateFast1mP(c, profileFor(ProfileConservative)).ShouldBuy {
		t.Fatal("1.35x should not trigger med/cons")
	}
	if !evaluateFast1mP(c, profileFor(ProfileAggressive)).ShouldBuy {
		t.Fatal("1.35x should trigger aggressive")
	}
	c = flat1m(30)
	c = append(c, mk(30*60, 1.0, 1.012, 1.0, 1.010, 160))
	if !evaluateFast1mP(c, profileFor(ProfileMedium)).ShouldBuy || evaluateFast1mP(c, profileFor(ProfileConservative)).ShouldBuy {
		t.Fatal("1.6x thresholds")
	}
	c = flat1m(30)
	for i := len(c) - 10; i <= len(c)-7; i++ {
		c[i].High = 1.02
	}
	c = append(c, mk(30*60, 1.0, 1.016, 1.0, 1.015, 300))
	if evaluateFast1mP(c, profileFor(ProfileMedium)).ShouldBuy {
		t.Fatal("lookback 10 should block medium")
	}
	if !evaluateFast1mP(c, profileFor(ProfileAggressive)).ShouldBuy {
		t.Fatal("lookback 6 should trigger aggressive")
	}
	type ex struct {
		sl, tp, ta, td float64
		hold           int
	}
	exits := map[string]ex{ProfileConservative: {1.0, 1.5, 0.9, 0.45, 20}, ProfileMedium: {1.2, 1.8, 1.1, 0.55, 30}, ProfileAggressive: {1.6, 2.6, 1.5, 0.75, 45}}
	for id, x := range exits {
		ev := evaluateFast1mP(nil, profileFor(id))
		if ev.SLPct != x.sl || ev.TPPct != x.tp || ev.TrailActPct != x.ta || ev.TrailDistPct != x.td || ev.MaxHoldMin != x.hold {
			t.Fatalf("%s fast exits %+v", id, ev)
		}
	}
}

func TestProfileTags(t *testing.T) {
	if profileTag(engineTag("dual", "A"), "aggressive") != "Dual/1h · Arrisc." || profileTag("Rápido 1m", "conservative") != "Rápido 1m · Cons." || profileTag("Manual", "") != "Manual · Med." {
		t.Fatal("profile tags")
	}
}
