package main

import "testing"

func mk(ts int64, o, h, l, c, v float64) Candle {
	return Candle{TS: ts, Open: o, High: h, Low: l, Close: c, Volume: v}
}

func TestClosedCandles(t *testing.T) {
	now := int64(1797748321) // 03:32 BRT
	bucket := (now / 3600) * 3600
	c := []Candle{mk(bucket-7200, 1, 1, 1, 1, 10), mk(bucket-3600, 1, 1, 1, 1, 10), mk(bucket, 1, 1, 1, 1, 0.1)}
	got := closedCandles(c, 3600, now)
	if len(got) != 2 || got[len(got)-1].TS != bucket-3600 {
		t.Fatalf("forming candle not dropped: %d", len(got))
	}
	c2 := []Candle{mk(bucket-7200, 1, 1, 1, 1, 10), mk(bucket-3600, 1, 1, 1, 1, 10)}
	if len(closedCandles(c2, 3600, now)) != 2 {
		t.Fatal("closed candle wrongly dropped")
	}
	b15 := (now / 900) * 900
	d := []Candle{mk(b15-900, 1, 1, 1, 1, 1), mk(b15, 1, 1, 1, 1, 1)}
	if len(closedCandles(d, 900, now)) != 1 {
		t.Fatal("forming 15m not dropped")
	}
}

func TestPartialVolumeBugFixed(t *testing.T) {
	now := int64(1797748321)
	bucket := (now / 3600) * 3600
	var c []Candle
	for i := 30; i >= 1; i-- {
		c = append(c, mk(bucket-int64(i)*3600, 1.0, 1.02, 0.99, 1.0, 1000))
	}
	// last closed candle: breakout with 2x volume
	c[len(c)-1] = mk(bucket-3600, 1.0, 1.10, 1.0, 1.09, 2000)
	// forming candle: tiny volume
	c = append(c, mk(bucket, 1.09, 1.12, 1.08, 1.11, 50))
	raw := evaluateMemeSniper1h(c, true)
	if raw.ShouldBuy {
		t.Fatal("sanity: raw forming evaluation should fail volume check")
	}
	ev := evaluateMemeSniper1h(closedCandles(c, 3600, now), true)
	if !ev.ShouldBuy {
		t.Fatalf("closed-candle breakout not detected: %s", ev.Reason)
	}
}

func TestBounce(t *testing.T) {
	var c []Candle
	px := 1.0
	for i := 0; i < 40; i++ {
		c = append(c, mk(int64(i)*900, px, px*1.002, px*0.998, px, 100))
		px *= 0.999
	}
	// sharp drop then green reversal
	last := c[len(c)-1].Close
	c = append(c, mk(40*900, last, last, last*0.95, last*0.955, 300))
	low := last * 0.955
	c = append(c, mk(41*900, low, low*1.02, low*0.999, low*1.015, 200))
	ev := evaluateBounce15m(c)
	if !ev.ShouldBuy {
		t.Fatalf("bounce not detected: %s rsi %.1f", ev.Reason, ev.RSI)
	}
	if ev.SLPct != 1.5 || ev.TPPct != 0 || ev.MaxHoldMin != 720 {
		t.Fatalf("bounce exits wrong: %+v", ev)
	}
}

func TestModesAndTags(t *testing.T) {
	if migrateMode("fast") != "fast" || migrateMode("rg2") != "dual" || migrateMode("bounce") != "bounce" {
		t.Fatal("migration")
	}
	if engineTag("dual", "A") != "Dual/1h" || engineTag("dual", "B") != "Dual/15m" || engineTag("meme_sniper", "A") != "Meme Sniper" || engineTag("bounce", "B") != "Bounce 15m" {
		t.Fatal("tags")
	}
	if !validMode("fast") || !validMode("dual") {
		t.Fatal("validMode")
	}
}

func flat1m(n int) []Candle {
	var c []Candle
	for i := 0; i < n; i++ {
		c = append(c, mk(int64(i)*60, 1.0, 1.001, 0.999, 1.0, 100))
	}
	return c
}

func TestFastClosedCandles1m(t *testing.T) {
	now := int64(1797748321)
	b := (now / 60) * 60
	c := []Candle{mk(b-120, 1, 1, 1, 1, 10), mk(b-60, 1, 1, 1, 1, 10), mk(b, 1, 1, 1, 1, 0.1)}
	if got := closedCandles(c, 60, now); len(got) != 2 || got[1].TS != b-60 {
		t.Fatalf("forming 1m candle not dropped: %d", len(got))
	}
	c2 := []Candle{mk(b-120, 1, 1, 1, 1, 10), mk(b-60, 1, 1, 1, 1, 10)}
	if len(closedCandles(c2, 60, now)) != 2 {
		t.Fatal("closed 1m candle wrongly dropped")
	}
	// A forming breakout candle must not trigger a signal once dropped.
	base := flat1m(30)
	start := int64(30) * 60
	forming := mk(start, 1.0, 1.03, 1.0, 1.025, 400)
	withForming := append(append([]Candle{}, base...), forming)
	if !evaluateFast1m(withForming).ShouldBuy {
		t.Fatal("sanity: forming breakout candle should look like a signal")
	}
	nowTs := start + 20
	if evaluateFast1m(closedCandles(withForming, 60, nowTs)).ShouldBuy {
		t.Fatal("forming 1m candle leaked into evaluation")
	}
}

func TestFastSetupABreakout(t *testing.T) {
	c := flat1m(30)
	c = append(c, mk(30*60, 1.0, 1.012, 1.0, 1.010, 200))
	ev := evaluateFast1m(c)
	if !ev.ShouldBuy || ev.StrategyName != "Rápido 1m" {
		t.Fatalf("setup A not detected: %s", ev.Reason)
	}
	// weak volume blocks setup A
	c2 := append([]Candle{}, c...)
	c2[len(c2)-1].Volume = 120
	if evaluateFast1m(c2).ShouldBuy {
		t.Fatal("setup A fired with volume < 1.5x SMA10")
	}
	// red candle blocks
	c3 := append([]Candle{}, c...)
	c3[len(c3)-1].Open = 1.011
	if evaluateFast1m(c3).ShouldBuy {
		t.Fatal("setup A fired on red candle")
	}
	// no breakout of previous 10 highs
	c4 := append([]Candle{}, c...)
	c4[len(c4)-1].Close = 1.0005
	if evaluateFast1m(c4).ShouldBuy {
		t.Fatal("setup A fired without breakout")
	}
}

func TestFastSetupBSnapback(t *testing.T) {
	var c []Candle
	px := 1.0
	for i := 0; i < 30; i++ {
		c = append(c, mk(int64(i)*60, px, px*1.0005, px*0.9995, px, 100))
		px *= 0.9998
	}
	last := c[len(c)-1].Close
	c = append(c, mk(30*60, last, last, last*0.97, last*0.972, 300))
	low := last * 0.972
	c = append(c, mk(31*60, low, low*1.012, low*0.999, low*1.01, 150))
	ev := evaluateFast1m(c)
	if !ev.ShouldBuy {
		t.Fatalf("setup B not detected: %s rsi %.1f", ev.Reason, ev.RSI)
	}
}

func TestFastExits(t *testing.T) {
	ev := evaluateFast1m(nil)
	if ev.SLPct != 1.2 || ev.TPPct != 1.8 || ev.TrailActPct != 1.1 || ev.TrailDistPct != 0.55 || ev.MaxHoldMin != 30 {
		t.Fatalf("fast exits wrong: %+v", ev)
	}
	if MaxFastSpreadPct != 0.25 {
		t.Fatalf("fast spread limit %.2f", MaxFastSpreadPct)
	}
}

func TestFastModeValid(t *testing.T) {
	if migrateMode("fast") != "fast" || migrateMode("rg2") != "dual" || migrateMode("bounce") != "bounce" {
		t.Fatal("migration")
	}
	if !validMode("fast") || !validMode("dual") || validMode("rg2") {
		t.Fatal("validMode")
	}
	if engineTag("fast", "F") != "Rápido 1m" || engineTag("dual", "A") != "Dual/1h" {
		t.Fatal("tags")
	}
	e := &Engine{}
	if e.modeLabel("fast") != "Rápido (1m)" {
		t.Fatal("label")
	}
}
