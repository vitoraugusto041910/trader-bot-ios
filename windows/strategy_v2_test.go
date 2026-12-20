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
	if migrateMode("fast") != "dual" || migrateMode("rg2") != "dual" || migrateMode("bounce") != "bounce" {
		t.Fatal("migration")
	}
	if engineTag("dual", "A") != "Dual/1h" || engineTag("dual", "B") != "Dual/15m" || engineTag("meme_sniper", "A") != "Meme Sniper" || engineTag("bounce", "B") != "Bounce 15m" {
		t.Fatal("tags")
	}
	if validMode("fast") || !validMode("dual") {
		t.Fatal("validMode")
	}
}
