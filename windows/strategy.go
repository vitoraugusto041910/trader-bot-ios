package main

import "math"

// calcEMA computes an exponential moving average seeded at vals[0].
func calcEMA(vals []float64, period int) []float64 {
	n := len(vals)
	out := make([]float64, n)
	if n == 0 {
		return out
	}
	k := 2.0 / float64(period+1)
	out[0] = vals[0]
	for i := 1; i < n; i++ {
		out[i] = vals[i]*k + out[i-1]*(1.0-k)
	}
	return out
}

// calcRSI computes Wilder's RSI(period).
func calcRSI(closes []float64, period int) float64 {
	n := len(closes)
	if n <= period {
		return 50.0
	}
	gains := 0.0
	losses := 0.0
	for i := 1; i <= period; i++ {
		d := closes[i] - closes[i-1]
		if d > 0 {
			gains += d
		} else {
			losses -= d
		}
	}
	avgG := gains / float64(period)
	avgL := losses / float64(period)
	for i := period + 1; i < n; i++ {
		d := closes[i] - closes[i-1]
		g, l := 0.0, 0.0
		if d > 0 {
			g = d
		} else {
			l = -d
		}
		avgG = (avgG*float64(period-1) + g) / float64(period)
		avgL = (avgL*float64(period-1) + l) / float64(period)
	}
	if avgL == 0 {
		if avgG == 0 {
			return 50.0
		}
		return 100.0
	}
	rs := avgG / avgL
	return 100.0 - 100.0/(1.0+rs)
}

// calcATR computes Wilder's Average True Range(period).
func calcATR(candles []Candle, period int) float64 {
	n := len(candles)
	if n <= period {
		return 0
	}
	sumTR := 0.0
	for i := 1; i <= period; i++ {
		tr := trueRange(candles[i], candles[i-1].Close)
		sumTR += tr
	}
	atr := sumTR / float64(period)
	for i := period + 1; i < n; i++ {
		tr := trueRange(candles[i], candles[i-1].Close)
		atr = (atr*float64(period-1) + tr) / float64(period)
	}
	return atr
}

func trueRange(c Candle, prevClose float64) float64 {
	tr1 := c.High - c.Low
	tr2 := math.Abs(c.High - prevClose)
	tr3 := math.Abs(c.Low - prevClose)
	tr := tr1
	if tr2 > tr {
		tr = tr2
	}
	if tr3 > tr {
		tr = tr3
	}
	return tr
}

// calcADX computes Wilder's ADX(period).
func calcADX(candles []Candle, period int) float64 {
	n := len(candles)
	if n < period*2+1 {
		return 0
	}
	trList := make([]float64, n)
	pDM := make([]float64, n)
	mDM := make([]float64, n)
	for i := 1; i < n; i++ {
		up := candles[i].High - candles[i-1].High
		dn := candles[i-1].Low - candles[i].Low
		if up > dn && up > 0 {
			pDM[i] = up
		}
		if dn > up && dn > 0 {
			mDM[i] = dn
		}
		trList[i] = trueRange(candles[i], candles[i-1].Close)
	}
	smTR, smP, smM := 0.0, 0.0, 0.0
	for i := 1; i <= period; i++ {
		smTR += trList[i]
		smP += pDM[i]
		smM += mDM[i]
	}
	dxVals := make([]float64, 0, n)
	for i := period; i < n; i++ {
		if i > period {
			smTR = smTR - smTR/float64(period) + trList[i]
			smP = smP - smP/float64(period) + pDM[i]
			smM = smM - smM/float64(period) + mDM[i]
		}
		if smTR <= 0 {
			continue
		}
		pDI := 100.0 * smP / smTR
		mDI := 100.0 * smM / smTR
		s := pDI + mDI
		if s > 0 {
			dxVals = append(dxVals, 100.0*math.Abs(pDI-mDI)/s)
		}
	}
	if len(dxVals) < period {
		return 0
	}
	adx := 0.0
	for i := 0; i < period; i++ {
		adx += dxVals[i]
	}
	adx /= float64(period)
	for i := period; i < len(dxVals); i++ {
		adx = (adx*float64(period-1) + dxVals[i]) / float64(period)
	}
	return adx
}

// closedCandles drops any candle still forming (c.TS + stepSec > now), preventing repainting/whipsaw.
func closedCandles(c []Candle, stepSec, now int64) []Candle {
	end := len(c)
	for end > 0 && c[end-1].TS+stepSec > now {
		end--
	}
	return c[:end]
}
