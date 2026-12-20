
/* Trader Bot iOS · motor de simulação (PAPER) portado 1:1 do SolanaTrader-v2 (Go).
   Todas as chamadas HTTP passam pelo proxy nativo Swift (nativeFetch) quando disponível. */
(function () {
  "use strict";

  // ---------------- Configuração (igual ao types.go) ----------------
  var USDC_MINT = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v";
  var USDC_DECIMALS = 6;
  var STARTING_BALANCE = 100.0;
  var TRADE_SIZE_USD = 20.0;
  var MAX_OPEN_POS = 2;
  var EXTRA_SLIP_BPS = 5.0;
  var SOLANA_FEE_USD = 0.0033;
  var MAX_MEME_SPREAD_PCT = 0.30;
  var JUP_BASE = "https://lite-api.jup.ag";
  var GECKO_BASE = "https://api.geckoterminal.com/api/v2";
  var DEX_BASE = "https://api.dexscreener.com";
  var STATE_KEY = "trader_bot_state_v1";

  var ALL_TOKENS = [
    { symbol: "WIF", mint: "EKpQGSJtjMFqKZ9KQanSqYXRcF8fBopzLHYxdM65zcjm", decimals: 6, pool: "EP2ib6dYdEeqD8MfE2ezHCxX3kP3K2eLKkirfPm5eyMx", group: "memecoins" },
    { symbol: "FARTCOIN", mint: "9BB6NFEcjBCtnNLFko2FqVQBq8HHM13kCyYcdQbgpump", decimals: 6, pool: "Bzc9NZfMqkXR6fz1DBph7BDf9BroyEf6pnzESP7v5iiw", group: "memecoins" },
    { symbol: "BOME", mint: "ukHH6c7mMyiWCf1b9pnWe25TSpkDDt3H5pQZgZ74J82", decimals: 6, pool: "DSUvc5qf5LJHHV5e2tD184ixotSnCnwj7i4jJa4Xsrmt", group: "memecoins" },
    { symbol: "BONK", mint: "DezXAZ8z7PnrnRJjz3wXBoRgixCa6xjnB7YaB1pPB263", decimals: 5, pool: "5zpyutJu9ee6jFymDGoK7F6S5Kczqtc9FomP3ueKuyA9", group: "both" },
    { symbol: "POPCAT", mint: "7GCihgDB8fe6KNjn2MYtkzZcRjQy3t9GHdC8uHYmW2hr", decimals: 9, pool: "FRhB8L7Y9Qq41qZXYLtC2nw8An1RJfLLxRF2x9RwLLMo", group: "memecoins" },
    { symbol: "MEW", mint: "MEW1gQWJ3nEXg2qgERiKu7FAFj79PHvQVREQUzScPP5", decimals: 5, pool: "879F697iuDJGMevRkRcnW21fcXiAeLJK1ffsw2ATebce", group: "memecoins" },
    { symbol: "SOL", mint: "So11111111111111111111111111111111111111112", decimals: 9, pool: "Czfq3xZZDmsdGdUyrNLtRhGc47cXcZtLG4crryfu44zE", group: "majors" },
    { symbol: "JUP", mint: "JUPyiwrYJFskUPiHa7hkeR8VUtAeFoSYbKedZNsDvCN", decimals: 6, pool: "HfgjZDmexhFVD28Vkb1NbQwWeXP3uDcVTLPjSGHmRHhL", group: "majors" },
    { symbol: "RAY", mint: "4k3Dyjzvzp8eMZWUXbBCjEvwSkkk59S5iCNLY3QrkX6R", decimals: 6, pool: "6UmmUiYoBjSrhakAobJw8BvkmJtDVxaeBtbt7rxWo1mg", group: "majors" }
  ];

  function tokensForUniverse(univ) {
    return ALL_TOKENS.filter(function (t) {
      if (univ === "majors") return t.group === "majors" || t.group === "both";
      if (univ === "all") return true;
      return t.group === "memecoins" || t.group === "both";
    });
  }
  function findToken(sym) {
    for (var i = 0; i < ALL_TOKENS.length; i++) if (ALL_TOKENS[i].symbol === sym) return ALL_TOKENS[i];
    return null;
  }
  function nowUnix() { return Math.floor(Date.now() / 1000); }
  function sleep(ms) { return new Promise(function (r) { setTimeout(r, ms); }); }
  function pow10(n) { return Math.pow(10, n); }

  // ---------------- Ponte nativa (Swift WKWebView) ----------------
  var Native = {
    pending: {},
    seq: 0,
    has: function (name) {
      return typeof window !== "undefined" && window.webkit && window.webkit.messageHandlers && !!window.webkit.messageHandlers[name];
    },
    call: function (name, payload, timeoutMs) {
      var self = this;
      return new Promise(function (resolve, reject) {
        var id = "n" + (++self.seq) + "_" + Date.now();
        var timer = setTimeout(function () {
          delete self.pending[id];
          reject(new Error("timeout na ponte nativa (" + name + ")"));
        }, timeoutMs || 30000);
        self.pending[id] = { resolve: resolve, reject: reject, timer: timer };
        payload.id = id;
        try {
          window.webkit.messageHandlers[name].postMessage(payload);
        } catch (e) {
          clearTimeout(timer);
          delete self.pending[id];
          reject(e);
        }
      });
    },
    resolve: function (id, ok, value) {
      var p = this.pending[id];
      if (!p) return;
      clearTimeout(p.timer);
      delete this.pending[id];
      if (ok) p.resolve(value); else p.reject(new Error(String(value || "erro nativo")));
    }
  };
  if (typeof window !== "undefined") {
    window.__nativeResolve = function (id, ok, value) { Native.resolve(id, ok, value); };
  }

  async function httpGetJSON(url, gecko) {
    var lastErr = null;
    for (var attempt = 0; attempt < 3; attempt++) {
      if (gecko) await geckoGate();
      try {
        var status, text;
        if (Native.has("nativeFetch")) {
          var r = await Native.call("nativeFetch", { url: url }, 25000);
          status = Number(r.status);
          text = String(r.body || "");
        } else {
          var resp = await fetch(url, { headers: { "Accept": "application/json" } });
          status = resp.status;
          text = await resp.text();
        }
        if (status === 429 || status >= 500) {
          lastErr = new Error("HTTP " + status);
          await sleep(status === 429 ? (attempt + 2) * 2500 : (attempt + 1) * 1500);
          continue;
        }
        if (status < 200 || status >= 300) throw new Error("HTTP " + status + ": " + text.slice(0, 160));
        return JSON.parse(text);
      } catch (e) {
        lastErr = e;
        if (/^HTTP 4/.test(e.message) && !/HTTP 429/.test(e.message)) throw e;
        await sleep((attempt + 1) * 700);
      }
    }
    throw lastErr || new Error("falha na requisição");
  }

  var geckoLast = 0, geckoChain = Promise.resolve();
  function geckoGate() {
    var p = geckoChain.then(async function () {
      var wait = 1600 - (Date.now() - geckoLast);
      if (wait > 0) await sleep(wait);
      geckoLast = Date.now();
    });
    geckoChain = p.catch(function () {});
    return p;
  }

  // ---------------- Persistência (UserDefaults via Swift) ----------------
  var memStore = {};
  async function storeLoad(key) {
    try {
      if (Native.has("nativeStore")) {
        var r = await Native.call("nativeStore", { op: "load", key: key }, 8000);
        return r && typeof r.value === "string" ? r.value : null;
      }
      if (typeof localStorage !== "undefined") return localStorage.getItem(key);
    } catch (e) { /* ignore */ }
    return memStore[key] || null;
  }
  function storeSave(key, value) {
    try {
      if (Native.has("nativeStore")) {
        Native.call("nativeStore", { op: "save", key: key, value: value }, 8000).catch(function () {});
        return;
      }
      if (typeof localStorage !== "undefined") { localStorage.setItem(key, value); return; }
    } catch (e) { /* ignore */ }
    memStore[key] = value;
  }
  function setKeepAwake(on) {
    try {
      if (Native.has("nativeKeepAwake")) window.webkit.messageHandlers.nativeKeepAwake.postMessage({ enabled: !!on });
    } catch (e) { /* ignore */ }
  }

  // ---------------- Mercado (market.go) ----------------
  var candleCache = {};
  var spreadCache = {};

  async function getPrices(tokens) {
    var prices = {};
    var ids = tokens.map(function (t) { return t.mint; }).join(",");
    var err = null;
    try {
      var jup = await httpGetJSON(JUP_BASE + "/price/v3?ids=" + encodeURIComponent(ids), false);
      tokens.forEach(function (t) {
        var v = jup && jup[t.mint];
        if (v && Number(v.usdPrice) > 0) prices[t.symbol] = Number(v.usdPrice);
      });
    } catch (e) { err = e; }
    for (var i = 0; i < tokens.length; i++) {
      var t = tokens[i];
      if (prices[t.symbol] > 0) continue;
      try {
        var px = await getDexScreenerPrice(t.mint);
        if (px > 0) prices[t.symbol] = px;
      } catch (e2) { /* ignore */ }
    }
    if (Object.keys(prices).length === 0) throw err || new Error("nenhum preço retornado");
    return prices;
  }

  async function getDexScreenerPrice(mint) {
    var resp = await httpGetJSON(DEX_BASE + "/latest/dex/tokens/" + encodeURIComponent(mint), false);
    var bestLiq = -1, bestPx = 0;
    ((resp && resp.pairs) || []).forEach(function (p) {
      if (p.chainId !== "solana") return;
      var px = parseFloat(p.priceUsd);
      if (!(px > 0)) return;
      var liq = (p.liquidity && Number(p.liquidity.usd)) || 0;
      if (liq > bestLiq) { bestLiq = liq; bestPx = px; }
    });
    if (bestPx <= 0) throw new Error("sem preço DexScreener");
    return bestPx;
  }

  async function fetchJupiterQuote(inputMint, outputMint, amount) {
    var u = JUP_BASE + "/swap/v1/quote?inputMint=" + encodeURIComponent(inputMint) + "&outputMint=" + encodeURIComponent(outputMint) +
      "&amount=" + String(amount) + "&slippageBps=50&swapMode=ExactIn";
    var d = await httpGetJSON(u, false);
    var inAmt = parseInt(d.inAmount, 10), outAmt = parseInt(d.outAmount, 10);
    if (!(outAmt > 0) || isNaN(inAmt)) throw new Error("cotação inválida");
    var labels = (d.routePlan || []).map(function (rp) { return rp.swapInfo && rp.swapInfo.label ? String(rp.swapInfo.label).trim() : ""; }).filter(Boolean);
    return {
      in_amount: inAmt,
      out_amount: outAmt,
      price: 0,
      price_impact_pct: (parseFloat(d.priceImpactPct) || 0) * 100,
      route: labels.length ? "Jupiter · " + labels.join(" > ") : "Jupiter",
      fallback: false
    };
  }

  async function getRoundTripSpreadPct(tok) {
    var c = spreadCache[tok.symbol];
    if (c && Date.now() - c.at < 5 * 60 * 1000) return c.spread;
    var usdcIn = Math.round(TRADE_SIZE_USD * pow10(USDC_DECIMALS));
    var buyQ = await fetchJupiterQuote(USDC_MINT, tok.mint, usdcIn);
    if (!(buyQ.out_amount > 0)) throw new Error("cotação de compra");
    var sellQ = await fetchJupiterQuote(tok.mint, USDC_MINT, buyQ.out_amount);
    if (!(sellQ.out_amount > 0)) throw new Error("cotação de venda");
    var usdcBack = sellQ.out_amount / pow10(USDC_DECIMALS);
    var spread = Math.max(0, (1 - usdcBack / TRADE_SIZE_USD) * 100);
    spreadCache[tok.symbol] = { at: Date.now(), spread: spread };
    return spread;
  }

  async function getBuyQuote(tok, usdSize, fallbackSpot) {
    var usdcIn = Math.round(usdSize * pow10(USDC_DECIMALS));
    try {
      var q = await fetchJupiterQuote(USDC_MINT, tok.mint, usdcIn);
      if (q.out_amount > 0) {
        var qty = q.out_amount / pow10(tok.decimals);
        q.price = (usdSize / qty) * (1 + EXTRA_SLIP_BPS / 10000);
        return q;
      }
    } catch (e) { /* fallback */ }
    var execPx = fallbackSpot * 1.0015;
    return { in_amount: usdcIn, out_amount: Math.round((usdSize / execPx) * pow10(tok.decimals)), price: execPx, price_impact_pct: 0, route: "Spot + 15bps (fallback)", fallback: true };
  }

  async function getSellQuote(tok, qty, fallbackSpot) {
    var rawIn = Math.round(qty * pow10(tok.decimals));
    if (rawIn <= 0) rawIn = 1;
    try {
      var q = await fetchJupiterQuote(tok.mint, USDC_MINT, rawIn);
      if (q.out_amount > 0) {
        var usdcOut = q.out_amount / pow10(USDC_DECIMALS);
        q.price = (usdcOut / qty) * (1 - EXTRA_SLIP_BPS / 10000);
        return q;
      }
    } catch (e) { /* fallback */ }
    var execPx = fallbackSpot * 0.9985;
    return { in_amount: rawIn, out_amount: Math.round((qty * execPx) * pow10(USDC_DECIMALS)), price: execPx, price_impact_pct: 0, route: "Spot - 15bps (fallback)", fallback: true };
  }

  async function fetchGeckoOHLCV(pool, unit, aggregate, limit) {
    if (limit > 1000) limit = 1000;
    var u = GECKO_BASE + "/networks/solana/pools/" + encodeURIComponent(pool) + "/ohlcv/" + unit +
      "?aggregate=" + aggregate + "&limit=" + limit + "&currency=usd&token=base";
    var resp = await httpGetJSON(u, true);
    var rows = (resp && resp.data && resp.data.attributes && resp.data.attributes.ohlcv_list) || [];
    return rows.filter(function (r) { return r && r.length >= 6; }).map(function (r) {
      return { ts: Math.floor(r[0]), open: r[1], high: r[2], low: r[3], close: r[4], volume: r[5] };
    });
  }

  function normalizeAndFillCandles(input, stepSec) {
    if (!input || !input.length) return [];
    var dedup = {};
    input.forEach(function (c) { if (c.close > 0) dedup[c.ts] = c; });
    var keys = Object.keys(dedup).map(Number).sort(function (a, b) { return a - b; });
    if (!keys.length) return [];
    var filled = [dedup[keys[0]]];
    for (var i = 1; i < keys.length; i++) {
      var c = dedup[keys[i]];
      var t = filled[filled.length - 1].ts + stepSec;
      var gaps = 0;
      while (t < c.ts && gaps < 120) {
        var pc = filled[filled.length - 1].close;
        filled.push({ ts: t, open: pc, high: pc, low: pc, close: pc, volume: 0 });
        t += stepSec;
        gaps++;
      }
      filled.push(c);
    }
    return filled;
  }

  function resampleCandles(input, targetSec) {
    if (!input || !input.length) return [];
    var sorted = input.slice().sort(function (a, b) { return a.ts - b.ts; });
    var out = [];
    sorted.forEach(function (c) {
      var bucket = Math.floor(c.ts / targetSec) * targetSec;
      if (!out.length || out[out.length - 1].ts !== bucket) {
        out.push({ ts: bucket, open: c.open, high: c.high, low: c.low, close: c.close, volume: c.volume });
      } else {
        var cur = out[out.length - 1];
        if (c.high > cur.high) cur.high = c.high;
        if (c.low < cur.low) cur.low = c.low;
        cur.close = c.close;
        cur.volume += c.volume;
      }
    });
    return out;
  }

  async function getCandles(pool, tf, limit) {
    var ttl = (tf === "15m" || tf === "1h") ? 60000 : 25000;
    var key = pool + ":" + tf + ":" + limit;
    var ce = candleCache[key];
    if (ce && Date.now() - ce.at < ttl && ce.candles.length) return ce.candles.slice();
    var unit = "minute", agg = 1, stepSec = 60;
    if (tf === "1m") { unit = "minute"; agg = 1; stepSec = 60; }
    else if (tf === "5m") { unit = "minute"; agg = 5; stepSec = 300; }
    else if (tf === "15m") { unit = "minute"; agg = 15; stepSec = 900; }
    else if (tf === "1h") { unit = "hour"; agg = 1; stepSec = 3600; }
    else { unit = "minute"; agg = 15; stepSec = 900; }
    var candles;
    try {
      candles = await fetchGeckoOHLCV(pool, unit, agg, limit);
    } catch (e) {
      if (ce && ce.candles.length) return ce.candles.slice();
      throw e;
    }
    if (!candles.length && tf === "15m") {
      try { var c5 = await fetchGeckoOHLCV(pool, "minute", 5, 600); if (c5.length) candles = resampleCandles(c5, 900); } catch (e5) { /* ignore */ }
    }
    if (!candles.length && tf === "1h") {
      try { var c15 = await fetchGeckoOHLCV(pool, "minute", 15, 300); if (c15.length) candles = resampleCandles(c15, 3600); } catch (e15) { /* ignore */ }
    }
    candles = normalizeAndFillCandles(candles, stepSec);
    if (candles.length) candleCache[key] = { at: Date.now(), candles: candles };
    return candles.slice();
  }

  // ---------------- Estratégias (strategy.go) ----------------
  function calcEMA(vals, period) {
    var n = vals.length, out = new Array(n);
    if (!n) return out;
    var k = 2 / (period + 1);
    out[0] = vals[0];
    for (var i = 1; i < n; i++) out[i] = vals[i] * k + out[i - 1] * (1 - k);
    return out;
  }

  function calcRSI(closes, period) {
    var n = closes.length;
    if (n <= period) return 50;
    var gains = 0, losses = 0, i, diff;
    for (i = 1; i <= period; i++) {
      diff = closes[i] - closes[i - 1];
      if (diff > 0) gains += diff; else losses -= diff;
    }
    var avgGain = gains / period, avgLoss = losses / period;
    for (i = period + 1; i < n; i++) {
      diff = closes[i] - closes[i - 1];
      var g = diff > 0 ? diff : 0, l = diff < 0 ? -diff : 0;
      avgGain = (avgGain * (period - 1) + g) / period;
      avgLoss = (avgLoss * (period - 1) + l) / period;
    }
    if (avgLoss === 0) return avgGain === 0 ? 50 : 100;
    return 100 - 100 / (1 + avgGain / avgLoss);
  }

  function calcBB(closes, period, k) {
    var n = closes.length;
    if (n < period) {
      if (!n) return { mid: 0, upper: 0, lower: 0, width: 0 };
      var c = closes[n - 1];
      return { mid: c, upper: c, lower: c, width: 0 };
    }
    var slice = closes.slice(n - period), sum = 0, i;
    for (i = 0; i < slice.length; i++) sum += slice[i];
    var mid = sum / period, vs = 0;
    for (i = 0; i < slice.length; i++) vs += (slice[i] - mid) * (slice[i] - mid);
    var std = Math.sqrt(vs / period);
    var upper = mid + k * std, lower = mid - k * std;
    return { mid: mid, upper: upper, lower: lower, width: mid > 0 ? (upper - lower) / mid : 0 };
  }

  function calcADX(candles, period) {
    var n = candles.length;
    if (n < period * 2 + 2) return 22;
    var tr = new Array(n).fill(0), plusDM = new Array(n).fill(0), minusDM = new Array(n).fill(0);
    for (var i = 1; i < n; i++) {
      var h = candles[i].high, l = candles[i].low, pc = candles[i - 1].close;
      tr[i] = Math.max(h - l, Math.abs(h - pc), Math.abs(l - pc));
      var up = candles[i].high - candles[i - 1].high;
      var dn = candles[i - 1].low - candles[i].low;
      if (up > dn && up > 0) plusDM[i] = up;
      if (dn > up && dn > 0) minusDM[i] = dn;
    }
    var smTR = 0, smP = 0, smM = 0;
    for (i = 1; i <= period; i++) { smTR += tr[i]; smP += plusDM[i]; smM += minusDM[i]; }
    var dxList = [];
    for (i = period + 1; i < n; i++) {
      smTR = smTR - smTR / period + tr[i];
      smP = smP - smP / period + plusDM[i];
      smM = smM - smM / period + minusDM[i];
      if (smTR <= 0) continue;
      var pdi = 100 * smP / smTR, mdi = 100 * smM / smTR, denom = pdi + mdi;
      if (denom > 0) dxList.push(100 * Math.abs(pdi - mdi) / denom);
    }
    if (dxList.length < period) return 22;
    var adx = 0;
    for (i = 0; i < period; i++) adx += dxList[i];
    adx /= period;
    for (i = period; i < dxList.length; i++) adx = (adx * (period - 1) + dxList[i]) / period;
    return adx;
  }

  function closesOf(c) { return c.map(function (x) { return x.close; }); }
  function f2(v) { return (v >= 0 ? "+" : "") + v.toFixed(2); }

  // SOL 1h close > EMA(20) OU retorno 4h > -2.0% (MS2d_BO20_RelaxedSOL)
  function evaluateSolTrendGate(sol1h) {
    var n = sol1h.length;
    if (n < 21) return { ok: true, note: "SOL gate: ok (aquecendo)" };
    var closes = closesOf(sol1h);
    var ema20 = calcEMA(closes, 20);
    var cNow = closes[n - 1];
    var ret4h = (n >= 5 && closes[n - 5] > 0) ? (cNow / closes[n - 5] - 1) * 100 : 0;
    var ok = cNow > ema20[n - 1] || ret4h > -2.0;
    if (ok) return { ok: true, note: "SOL 1h OK (4h " + f2(ret4h) + "%)" };
    return { ok: false, note: "SOL em queda (4h " + f2(ret4h) + "% · bloqueado)" };
  }

  // Meme Sniper 1h (vencedora MS2d_BO20_RelaxedSOL): rompimento 20h + vol >= 1.6x SMA20 + gate SOL,
  // SL 4.5%, trailing ativa em +4% seguindo 3% abaixo do pico, máx 48h.
  function evaluateMemeSniper1h(candles1h, solGateOK) {
    var ev = { should_buy: false, strategy: "Meme Sniper (1h)", regime: "Meme 1h BO20", adx: 0, rsi: 0, reason: "", readiness: 0,
      sl_pct: 4.5, tp_pct: 0, trail_act_pct: 4.0, trail_dist_pct: 3.0, max_hold_min: 48 * 60 };
    var n = candles1h.length;
    if (n < 25) { ev.reason = "aguardando velas 1h"; ev.readiness = 15; return ev; }
    var closes = closesOf(candles1h);
    ev.rsi = calcRSI(closes, 14);
    ev.adx = calcADX(candles1h, 14);
    var cur = candles1h[n - 1], high20 = 0, volSum = 0;
    for (var i = n - 21; i < n - 1; i++) {
      if (candles1h[i].high > high20) high20 = candles1h[i].high;
      volSum += candles1h[i].volume;
    }
    var avgVol = volSum / 20;
    var volRatio = avgVol > 0 ? cur.volume / avgVol : 1;
    if (!solGateOK) {
      ev.regime = "SOL Gate Bloq."; ev.readiness = 15; ev.reason = "SOL 1h em queda forte (proteção)";
      return ev;
    }
    if (high20 > 0 && cur.close > high20 && (avgVol === 0 || volRatio >= 1.6)) {
      ev.should_buy = true;
      ev.reason = "Rompimento 20h · vol " + volRatio.toFixed(1) + "x · trail +4%/3%";
      ev.readiness = 96;
      return ev;
    }
    var distPct = (high20 > 0 && cur.close < high20) ? (high20 - cur.close) / high20 * 100 : 0;
    var readiness = Math.max(18, 78 - distPct * 10);
    if (volRatio >= 1.3) readiness += 8;
    ev.readiness = Math.min(82, readiness);
    ev.reason = "esp. romp. 20h (-" + distPct.toFixed(2) + "%) · vol " + volRatio.toFixed(1) + "x";
    return ev;
  }

  function evaluateFast1m(candles) {
    var ev = { should_buy: false, strategy: "Modo rápido (1m)", regime: "Rápido 1m", adx: 0, rsi: 0, reason: "", readiness: 0,
      sl_pct: 0.6, tp_pct: 1.0, trail_act_pct: 0, trail_dist_pct: 0, max_hold_min: 15 };
    var n = candles.length;
    if (n < 18) { ev.reason = "aguardando velas 1m"; ev.readiness = 15; return ev; }
    var closes = closesOf(candles);
    var rsi7 = calcRSI(closes, 7);
    var ema5 = calcEMA(closes, 5), ema13 = calcEMA(closes, 13);
    ev.rsi = rsi7;
    var cNow = closes[n - 1], cPrev = closes[n - 2], cPrev2 = closes[n - 3], cPrev3 = closes[n - 4];
    if (rsi7 < 42 && cNow > cPrev) { ev.should_buy = true; ev.reason = "RSI7 " + rsi7.toFixed(1) + " · repique 1m"; ev.readiness = 95; return ev; }
    if (ema5[n - 2] <= ema13[n - 2] && ema5[n - 1] > ema13[n - 1]) { ev.should_buy = true; ev.reason = "Cruzamento EMA5 > EMA13 (1m)"; ev.readiness = 92; return ev; }
    var max8 = 0;
    for (var i = n - 9; i < n - 1; i++) if (candles[i].high > max8) max8 = candles[i].high;
    if (max8 > 0 && cNow > max8) { ev.should_buy = true; ev.reason = "Rompimento curto 8 velas (1m)"; ev.readiness = 90; return ev; }
    if (cNow > cPrev && cPrev > cPrev2 && cPrev2 > cPrev3) { ev.should_buy = true; ev.reason = "3 altas seguidas (1m)"; ev.readiness = 88; return ev; }
    var readiness = 30;
    if (rsi7 < 48) readiness += (48 - rsi7) * 1.5;
    if (ema5[n - 1] > ema13[n - 1]) readiness += 18;
    if (cNow > cPrev) readiness += 12;
    ev.readiness = Math.min(78, Math.max(18, readiness));
    ev.reason = "RSI7 " + rsi7.toFixed(1) + " · aguardando gatilho 1m";
    return ev;
  }

  function evaluateRG215m(candles) {
    var ev = { should_buy: false, strategy: "RG2 (15m)", regime: "", adx: 0, rsi: 0, reason: "", readiness: 0,
      sl_pct: 1.5, tp_pct: 3.0, trail_act_pct: 0, trail_dist_pct: 0, max_hold_min: 360 };
    var n = candles.length;
    if (n < 60) { ev.regime = "Carregando"; ev.reason = "aguardando histórico 15m"; ev.readiness = 15; return ev; }
    var closes = closesOf(candles);
    var adx = calcADX(resampleCandles(candles, 3600), 14);
    var rsi14 = calcRSI(closes, 14);
    ev.adx = adx; ev.rsi = rsi14;
    var cNow = closes[n - 1], cPrev = closes[n - 2];
    if (adx < 20) {
      ev.regime = "Lateral (MR1)"; ev.tp_pct = 3.0;
      var lower = calcBB(closes, 20, 2).lower;
      if ((cNow <= lower * 1.002 || cPrev <= lower) && rsi14 <= 32 && cNow >= cPrev) {
        ev.should_buy = true; ev.strategy = "RG2 · MR1";
        ev.reason = "ADX " + adx.toFixed(1) + " · RSI " + rsi14.toFixed(1) + " · repique BB";
        ev.readiness = 94;
        return ev;
      }
      var rd = 25;
      if (rsi14 < 45) rd += (45 - rsi14) * 1.8;
      ev.readiness = Math.min(76, Math.max(15, rd));
      ev.reason = "ADX " + adx.toFixed(1) + " · RSI " + rsi14.toFixed(1) + " · esp. repique";
      return ev;
    }
    if (adx > 25) {
      ev.regime = "Tendência (BO2)"; ev.tp_pct = 4.5;
      var high20 = 0, volSum = 0;
      for (var i = n - 21; i < n - 1; i++) {
        if (candles[i].high > high20) high20 = candles[i].high;
        volSum += candles[i].volume;
      }
      var avgVol = volSum / 20, curVol = candles[n - 1].volume;
      var curW = calcBB(closes, 20, 2).width;
      if (high20 > 0 && cNow > high20 && (avgVol === 0 || curVol >= avgVol * 1.4)) {
        ev.should_buy = true; ev.strategy = "RG2 · BO2";
        ev.reason = "ADX " + adx.toFixed(1) + " · rompimento 20v (BB " + (curW * 100).toFixed(2) + "%)";
        ev.readiness = 94;
        return ev;
      }
      var distPct = high20 > 0 ? (high20 - cNow) / high20 * 100 : 0;
      ev.readiness = Math.min(76, Math.max(20, 75 - distPct * 15));
      ev.reason = "ADX " + adx.toFixed(1) + " · esp. rompimento (" + Math.max(0, distPct).toFixed(2) + "%)";
      return ev;
    }
    ev.regime = "Neutro"; ev.readiness = 22;
    ev.reason = "ADX " + adx.toFixed(1) + " (faixa neutra 20-25)";
    return ev;
  }

  function evaluateForMode(mode, candles, solOK) {
    if (mode === "fast") return evaluateFast1m(candles);
    if (mode === "rg2") return evaluateRG215m(candles);
    return evaluateMemeSniper1h(candles, solOK);
  }
  function timeframeForMode(mode) {
    if (mode === "fast") return ["1m", 90];
    if (mode === "rg2") return ["15m", 160];
    return ["1h", 72];
  }
  function modeLabel(mode) {
    if (mode === "meme_sniper") return "Meme Sniper (1h)";
    if (mode === "fast") return "Modo rápido (1m)";
    if (mode === "rg2") return "RG2 (15m)";
    return mode;
  }

  // ---------------- Motor (engine.go) ----------------
  var idSeq = 0;
  function nextID(prefix) { idSeq++; return prefix + "-" + Date.now() + "-" + idSeq; }

  var E = {
    running: false,
    universe: "memecoins",
    mode: "meme_sniper",
    solGateOK: true,
    solGateNote: "SOL 1h: aguardando leitura",
    cashUSD: STARTING_BALANCE,
    startingUSD: STARTING_BALANCE,
    positions: [],
    trades: [],
    feed: [],
    counters: { analyzed: 0, skipped: 0, blocked: 0, trades: 0 },
    banner: { kind: "scan", text: "Meme Sniper · pronto · toque em Iniciar bot para simular memecoins", ts: nowUnix() },
    sessionStartTS: nowUnix(),
    lastCycleTS: 0,
    cycleCount: 0,
    activeStage: "Idle",
    connected: false,
    lastError: "",
    pairs: {},
    busyCycle: false,
    loaded: false
  };
  ALL_TOKENS.forEach(function (t) {
    E.pairs[t.symbol] = { symbol: t.symbol, mint: t.mint, group: t.group, price: 0, change_pct: 0, spread_pct: 0, spread_blocked: false,
      regime: "Carregando", adx: 0, rsi: 0, signal_note: "buscando cotações...", readiness: 20, has_position: false, candles: [], updated_at: 0 };
  });

  var onChange = function () {};
  function changed() { try { onChange(); } catch (e) { /* ignore */ } }

  function pushFeed(badge, symbol, detail, value, tone) {
    E.feed.unshift({ id: nextID("ev"), ts: nowUnix(), badge: badge, symbol: symbol, detail: detail, value: value, tone: tone });
    if (E.feed.length > 100) E.feed.length = 100;
  }
  function setStage(stage) { E.activeStage = stage; changed(); }
  function hasPosition(sym) { return E.positions.some(function (p) { return p.symbol === sym; }); }

  function saveState() {
    var ps = {
      cash_usd: E.cashUSD, starting_usd: E.startingUSD, universe: E.universe, mode: E.mode,
      positions: E.positions, trades: E.trades, feed: E.feed, counters: E.counters, banner: E.banner,
      session_start_ts: E.sessionStartTS, cycle_count: E.cycleCount
    };
    storeSave(STATE_KEY, JSON.stringify(ps));
  }

  async function loadState() {
    var raw = await storeLoad(STATE_KEY);
    E.loaded = true;
    if (!raw) return;
    try {
      var ps = JSON.parse(raw);
      if (ps.starting_usd > 0) E.startingUSD = ps.starting_usd;
      if (typeof ps.cash_usd === "number" && ps.cash_usd >= 0) E.cashUSD = ps.cash_usd;
      if (["memecoins", "majors", "all"].indexOf(ps.universe) >= 0) E.universe = ps.universe;
      if (["meme_sniper", "fast", "rg2"].indexOf(ps.mode) >= 0) E.mode = ps.mode;
      if (Array.isArray(ps.positions)) E.positions = ps.positions;
      if (Array.isArray(ps.trades)) E.trades = ps.trades;
      if (Array.isArray(ps.feed)) E.feed = ps.feed;
      if (ps.counters) E.counters = { analyzed: ps.counters.analyzed || 0, skipped: ps.counters.skipped || 0, blocked: ps.counters.blocked || 0, trades: ps.counters.trades || 0 };
      if (ps.banner && ps.banner.text) E.banner = ps.banner;
      if (ps.session_start_ts > 0) E.sessionStartTS = ps.session_start_ts;
      if (ps.cycle_count > 0) E.cycleCount = ps.cycle_count;
      // Sempre reabre PAUSADO (o usuário toca em Iniciar bot).
      E.running = false;
      E.banner = { kind: "scan", text: "Sessão restaurada · toque em Iniciar bot para continuar", ts: nowUnix() };
    } catch (e) { /* estado corrompido: ignora */ }
  }

  function updatePositionsMark(prices) {
    E.positions.forEach(function (p) {
      if (prices[p.symbol] > 0) p.current_price = prices[p.symbol];
      if (p.current_price > 0 && p.entry_price > 0) {
        if (p.current_price > p.peak_price) p.peak_price = p.current_price;
        if (p.trail_act_pct > 0 && p.trail_dist_pct > 0) {
          var peakGain = (p.peak_price / p.entry_price - 1) * 100;
          if (peakGain >= p.trail_act_pct) {
            var newSL = p.peak_price * (1 - p.trail_dist_pct / 100);
            if (newSL > p.stop_loss) { p.stop_loss = newSL; p.trailing_active = true; }
          }
        }
        p.unrealized_usd = p.qty * p.current_price - p.cost_usd;
        p.unrealized_pct = (p.current_price / p.entry_price - 1) * 100;
      }
    });
  }

  function applyCandles(ps, candles, prices, tok) {
    ps.candles = candles.length > 48 ? candles.slice(candles.length - 48) : candles.slice();
    if (prices[tok.symbol] > 0) ps.price = prices[tok.symbol];
    else if (!ps.price) ps.price = ps.candles[ps.candles.length - 1].close;
    if (ps.candles[0].close > 0 && ps.price > 0) ps.change_pct = (ps.price - ps.candles[0].close) / ps.candles[0].close * 100;
  }

  async function refreshSolGate() {
    var solTok = findToken("SOL");
    try {
      var sol = await getCandles(solTok.pool, "1h", 60);
      if (sol.length < 21) { E.solGateOK = true; E.solGateNote = "SOL 1h: OK (fallback)"; return true; }
      var g = evaluateSolTrendGate(sol);
      E.solGateOK = g.ok; E.solGateNote = g.note;
      return g.ok;
    } catch (e) {
      E.solGateOK = true; E.solGateNote = "SOL 1h: OK (fallback)";
      return true;
    }
  }

  async function refreshPricesOnly() {
    try {
      var prices = await getPrices(ALL_TOKENS);
      var now = nowUnix();
      Object.keys(prices).forEach(function (s) { if (E.pairs[s]) { E.pairs[s].price = prices[s]; E.pairs[s].updated_at = now; } });
      E.connected = true; E.lastError = "";
      updatePositionsMark(prices);
    } catch (e) {
      E.lastError = e.message;
    }
    changed();
  }

  // Fila: ciclos/refresh nunca são descartados; esperam o anterior terminar.
  var cycleChain = Promise.resolve();
  function enqueue(fn) {
    var p = cycleChain.then(fn, fn);
    cycleChain = p.catch(function () {});
    return p;
  }

  function refreshMarketOnly() { return enqueue(refreshMarketOnlyInner); }

  async function refreshMarketOnlyInner() {
    E.busyCycle = true;
    try {
      setStage("Scout");
      var prices;
      try { prices = await getPrices(ALL_TOKENS); } catch (e) { E.lastError = e.message; setStage("Idle"); return; }
      var now = nowUnix();
      Object.keys(prices).forEach(function (s) { if (E.pairs[s]) { E.pairs[s].price = prices[s]; E.pairs[s].updated_at = now; } });
      E.connected = true; E.lastError = "";
      updatePositionsMark(prices);
      var mode = E.mode;
      var solOK = true;
      if (mode === "meme_sniper") solOK = await refreshSolGate();
      var tf = timeframeForMode(mode);
      var tokens = tokensForUniverse(E.universe);
      for (var i = 0; i < tokens.length; i++) {
        var tok = tokens[i];
        var candles = null, cErr = null;
        try { candles = await getCandles(tok.pool, tf[0], tf[1]); } catch (e) { cErr = e; }
        var spreadPct = 0, spreadBlocked = false;
        if (mode === "meme_sniper") {
          try { spreadPct = await getRoundTripSpreadPct(tok); spreadBlocked = spreadPct > MAX_MEME_SPREAD_PCT; } catch (e) { /* ignore */ }
        }
        var ps = E.pairs[tok.symbol];
        if (prices[tok.symbol] > 0) ps.price = prices[tok.symbol];
        if (spreadPct > 0) { ps.spread_pct = spreadPct; ps.spread_blocked = spreadBlocked; }
        if (!cErr && candles && candles.length) {
          applyCandles(ps, candles, prices, tok);
          var ev = evaluateForMode(mode, candles, solOK);
          ps.regime = ev.regime; ps.adx = ev.adx; ps.rsi = ev.rsi; ps.signal_note = ev.reason; ps.readiness = ev.readiness;
          if (spreadBlocked && mode === "meme_sniper") {
            ps.regime = "Spread Alto";
            ps.signal_note = "Spread " + spreadPct.toFixed(2) + "% > " + MAX_MEME_SPREAD_PCT.toFixed(2) + "% (bloqueado)";
            ps.readiness = 10;
          }
        }
        ps.updated_at = nowUnix();
        changed();
      }
    } finally {
      E.busyCycle = false;
      setStage("Idle");
    }
  }

  async function executeBuy(tok, amountUSD, strategy, reason, slPct, tpPct, trailAct, trailDist, maxHoldMin, fallbackSpot) {
    var q = await getBuyQuote(tok, amountUSD, fallbackSpot);
    if (!(q.price > 0)) throw new Error("cotação inválida para " + tok.symbol);
    var qty = amountUSD / q.price;
    var pos = {
      id: nextID("pos"), symbol: tok.symbol, mint: tok.mint, decimals: tok.decimals, qty: qty,
      entry_price: q.price, current_price: q.price, peak_price: q.price, cost_usd: amountUSD,
      stop_loss: q.price * (1 - slPct / 100), take_profit: tpPct > 0 ? q.price * (1 + tpPct / 100) : 0,
      trail_act_pct: trailAct, trail_dist_pct: trailDist, trailing_active: false, max_hold_min: maxHoldMin,
      opened_at: nowUnix(), strategy: strategy, route: q.route, reason: reason, unrealized_usd: 0, unrealized_pct: 0
    };
    if (E.cashUSD < amountUSD + SOLANA_FEE_USD) throw new Error("saldo insuficiente");
    E.cashUSD -= (amountUSD + SOLANA_FEE_USD);
    E.positions.push(pos);
    E.counters.trades++;
    if (E.pairs[tok.symbol]) { E.pairs[tok.symbol].has_position = true; E.pairs[tok.symbol].price = q.price; }
    E.banner = { kind: "buy", text: "✔ COMPRA $" + tok.symbol + " · $" + amountUSD.toFixed(2) + " · " + q.route, ts: nowUnix() };
    pushFeed("BUY", "$" + tok.symbol, reason + " · " + q.route, "$" + amountUSD.toFixed(2), "green");
    saveState();
    changed();
    return pos;
  }

  async function executeClose(posID, exitReason, fallbackSpot) {
    var pos = null;
    for (var i = 0; i < E.positions.length; i++) if (E.positions[i].id === posID) { pos = E.positions[i]; break; }
    if (!pos) throw new Error("posição já encerrada");
    var tok = findToken(pos.symbol);
    var q = await getSellQuote(tok, pos.qty, fallbackSpot);
    var exitPx = q.price > 0 ? q.price : fallbackSpot;
    var netProceeds = Math.max(0, pos.qty * exitPx - SOLANA_FEE_USD);
    var pnlUSD = netProceeds - pos.cost_usd - SOLANA_FEE_USD;
    var pnlPct = pos.cost_usd > 0 ? (pnlUSD / pos.cost_usd) * 100 : 0;
    var tr = {
      id: nextID("tr"), symbol: pos.symbol, side: "SELL", strategy: pos.strategy, entry_price: pos.entry_price, exit_price: exitPx,
      cost_usd: pos.cost_usd, proceeds_usd: netProceeds, pnl_usd: pnlUSD, pnl_pct: pnlPct, fee_usd: SOLANA_FEE_USD * 2,
      exit_reason: exitReason, route: q.route, opened_at: pos.opened_at, closed_at: nowUnix()
    };
    var idx = E.positions.indexOf(pos);
    if (idx < 0) throw new Error("posição já encerrada");
    E.positions.splice(idx, 1);
    E.cashUSD += netProceeds;
    E.trades.unshift(tr);
    if (E.trades.length > 100) E.trades.length = 100;
    if (E.pairs[pos.symbol]) { E.pairs[pos.symbol].has_position = hasPosition(pos.symbol); E.pairs[pos.symbol].price = exitPx; }
    var sign = pnlUSD < 0 ? "" : "+";
    var valStr = sign + "$" + pnlUSD.toFixed(2);
    if (pnlUSD >= 0 && exitReason !== "STOP") {
      E.banner = { kind: "sell", text: "✔ VENDIDO $" + pos.symbol + " " + sign + "$" + pnlUSD.toFixed(2) + " (" + sign + pnlPct.toFixed(2) + "%) · " + exitReason, ts: nowUnix() };
      pushFeed("SELL", "$" + pos.symbol, exitReason + " · " + q.route, valStr, "green");
    } else {
      E.banner = { kind: "stop", text: "▲ " + exitReason + " $" + pos.symbol + " " + sign + "$" + pnlUSD.toFixed(2) + " (" + sign + pnlPct.toFixed(2) + "%)", ts: nowUnix() };
      pushFeed("STOP", "$" + pos.symbol, exitReason + " · " + q.route, valStr, "red");
    }
    saveState();
    changed();
    return tr;
  }

  async function checkExits(prices) {
    var copy = E.positions.slice();
    var now = nowUnix();
    for (var i = 0; i < copy.length; i++) {
      var pos = copy[i];
      var px = prices[pos.symbol];
      if (!(px > 0)) continue;
      var reason = "";
      if (px <= pos.stop_loss) reason = pos.trailing_active ? "TRAILING" : "STOP";
      else if (pos.take_profit > 0 && px >= pos.take_profit) reason = "ALVO";
      else if (pos.max_hold_min > 0 && now - pos.opened_at >= pos.max_hold_min * 60) reason = "TEMPO";
      if (reason) { try { await executeClose(pos.id, reason, px); } catch (e) { /* ignore */ } }
    }
  }

  function runCycle() { return enqueue(runCycleInner); }

  async function runCycleInner() {
    E.busyCycle = true;
    try {
      setStage("Scout");
      var prices;
      try { prices = await getPrices(ALL_TOKENS); } catch (e) {
        E.lastError = e.message; E.connected = false;
        pushFeed("FILTER", "REDE", "Falha ao buscar preços: " + e.message, "ERRO", "red");
        return;
      }
      E.connected = true; E.lastError = "";
      var mode = E.mode;
      Object.keys(prices).forEach(function (s) { if (E.pairs[s]) E.pairs[s].price = prices[s]; });
      updatePositionsMark(prices);

      setStage("Exit");
      await checkExits(prices);

      var solOK = true;
      if (mode === "meme_sniper") solOK = await refreshSolGate();
      var tf = timeframeForMode(mode);
      var tokens = tokensForUniverse(E.universe);

      for (var i = 0; i < tokens.length; i++) {
        var tok = tokens[i];
        setStage("Filter");
        var spreadPct = 0, spreadBlocked = false;
        if (mode === "meme_sniper") {
          try { spreadPct = await getRoundTripSpreadPct(tok); spreadBlocked = spreadPct > MAX_MEME_SPREAD_PCT; } catch (e) { /* ignore */ }
        }
        var candles = null, cErr = null;
        try { candles = await getCandles(tok.pool, tf[0], tf[1]); } catch (e) { cErr = e; }
        var ps = E.pairs[tok.symbol];
        if (cErr || !candles || !candles.length) {
          E.counters.blocked++;
          pushFeed("FILTER", "$" + tok.symbol, "Sem velas GeckoTerminal", "BLOQ", "red");
          changed();
          continue;
        }
        if (spreadBlocked && mode === "meme_sniper") {
          E.counters.analyzed++; E.counters.blocked++;
          ps.spread_pct = spreadPct; ps.spread_blocked = true;
          applyCandles(ps, candles, prices, tok);
          ps.regime = "Spread Alto";
          ps.signal_note = "Spread " + spreadPct.toFixed(2) + "% > " + MAX_MEME_SPREAD_PCT.toFixed(2) + "% (bloqueado)";
          ps.readiness = 10;
          ps.updated_at = nowUnix();
          pushFeed("FILTER", "$" + tok.symbol, "Spread " + spreadPct.toFixed(2) + "% > " + MAX_MEME_SPREAD_PCT.toFixed(2) + "% (alto)", "BLOQ", "red");
          changed();
          continue;
        }
        setStage("Analyst");
        var ev = evaluateForMode(mode, candles, solOK);
        E.counters.analyzed++;
        applyCandles(ps, candles, prices, tok);
        if (spreadPct > 0) { ps.spread_pct = spreadPct; ps.spread_blocked = false; }
        ps.regime = ev.regime; ps.adx = ev.adx; ps.rsi = ev.rsi; ps.signal_note = ev.reason; ps.readiness = ev.readiness;
        ps.updated_at = nowUnix();

        if (!ev.should_buy) {
          E.counters.skipped++;
          pushFeed("SKIP", "$" + tok.symbol, ev.reason, "SKIP", "gray");
          changed();
          continue;
        }
        if (!E.running) continue;
        if (hasPosition(tok.symbol)) {
          E.counters.skipped++;
          pushFeed("SKIP", "$" + tok.symbol, "Já posicionado em $" + tok.symbol, "HOLD", "gray");
          changed();
          continue;
        }
        if (E.positions.length >= MAX_OPEN_POS) {
          E.counters.blocked++;
          pushFeed("FILTER", "$" + tok.symbol, "Limite de 2 posições abertas", "BLOQ", "red");
          changed();
          continue;
        }
        if (E.cashUSD < 5 + SOLANA_FEE_USD) {
          E.counters.blocked++;
          pushFeed("FILTER", "$" + tok.symbol, "Saldo livre insuficiente", "BLOQ", "red");
          changed();
          continue;
        }
        setStage("Sniper");
        var orderUSD = Math.min(TRADE_SIZE_USD, E.cashUSD - SOLANA_FEE_USD);
        try {
          await executeBuy(tok, orderUSD, ev.strategy, ev.reason, ev.sl_pct, ev.tp_pct, ev.trail_act_pct, ev.trail_dist_pct, ev.max_hold_min, ps.price);
        } catch (e) {
          pushFeed("FILTER", "$" + tok.symbol, "Falha na compra simulada: " + e.message, "ERRO", "red");
        }
      }

      E.cycleCount++;
      E.lastCycleTS = nowUnix();
      if (E.running && E.banner.kind === "scan") {
        E.banner = E.positions.length > 0
          ? { kind: "scan", text: "Exit · monitorando " + E.positions.length + " posição(ões) com SL/trailing ao vivo", ts: nowUnix() }
          : { kind: "scan", text: "Scout · ciclo #" + E.cycleCount + " · escaneando " + tokens.length + " pares (" + modeLabel(mode) + ")", ts: nowUnix() };
      }
      saveState();
    } finally {
      E.busyCycle = false;
      setStage("Idle");
    }
  }

  function start() {
    var already = E.running;
    E.running = true;
    if (!E.sessionStartTS) E.sessionStartTS = nowUnix();
    E.banner = { kind: "scan", text: "Scout · operando automaticamente (" + modeLabel(E.mode) + ")", ts: nowUnix() };
    if (!already) pushFeed("SCAN", "SISTEMA", "Bot iniciado · " + modeLabel(E.mode), "ATIVO", "blue");
    setKeepAwake(true);
    saveState();
    changed();
    setTimeout(function () { runCycle(); }, 50);
  }

  function stop() {
    var was = E.running;
    E.running = false;
    E.activeStage = "Idle";
    E.banner = { kind: "scan", text: "Pausado · toque em Iniciar bot para retomar", ts: nowUnix() };
    if (was) pushFeed("SCAN", "SISTEMA", "Bot pausado pelo usuário", "PAUSA", "gray");
    setKeepAwake(false);
    saveState();
    changed();
  }

  function setMode(mode) {
    if (["meme_sniper", "fast", "rg2"].indexOf(mode) < 0) throw new Error("modo inválido: " + mode);
    if (E.mode !== mode) { E.mode = mode; pushFeed("SCAN", "MODO", "Alterado para " + modeLabel(mode), mode.toUpperCase(), "blue"); }
    saveState(); changed();
    refreshMarketOnly();
  }

  function setUniverse(univ) {
    if (["memecoins", "majors", "all"].indexOf(univ) < 0) throw new Error("universo inválido: " + univ);
    if (E.universe !== univ) {
      E.universe = univ;
      var label = univ === "majors" ? "Majors (4 pares)" : (univ === "all" ? "Todos (9 pares)" : "Memecoins (6 pares)");
      pushFeed("SCAN", "UNIVERSO", "Alterado para " + label, univ.toUpperCase(), "blue");
    }
    saveState(); changed();
    refreshMarketOnly();
  }

  function reset() {
    E.cashUSD = STARTING_BALANCE; E.startingUSD = STARTING_BALANCE;
    E.positions = []; E.trades = []; E.feed = [];
    E.counters = { analyzed: 0, skipped: 0, blocked: 0, trades: 0 };
    E.cycleCount = 0;
    E.sessionStartTS = nowUnix();
    E.banner = { kind: "scan", text: "Saldo resetado para $100.00 · pronto para simular", ts: nowUnix() };
    pushFeed("SCAN", "RESET", "Conta de simulação zerada", "$100.00", "blue");
    Object.keys(E.pairs).forEach(function (s) { E.pairs[s].has_position = false; });
    saveState(); changed();
  }

  async function simBuy(symbol, amountUSD) {
    symbol = String(symbol || "").toUpperCase().trim();
    var tok = findToken(symbol);
    if (!tok) throw new Error("par desconhecido: " + symbol);
    if (!(amountUSD >= 5)) amountUSD = 5;
    if (E.cashUSD < amountUSD + SOLANA_FEE_USD) throw new Error("saldo insuficiente ($" + E.cashUSD.toFixed(2) + " disponível)");
    var spot = E.pairs[tok.symbol].price;
    if (!(spot > 0)) {
      try { var pr = await getPrices([tok]); if (pr[tok.symbol] > 0) spot = pr[tok.symbol]; } catch (e) { /* ignore */ }
    }
    if (!(spot > 0)) throw new Error("sem preço ao vivo para " + tok.symbol);
    var sl = 4.5, tp = 0, ta = 4, td = 3, mh = 48 * 60, strat = "Manual · Meme Sniper";
    if (E.mode === "fast") { sl = 0.6; tp = 1.0; ta = 0; td = 0; mh = 15; strat = "Manual · Rápido"; }
    else if (E.mode === "rg2") { sl = 1.5; tp = 3.0; ta = 0; td = 0; mh = 360; strat = "Manual · RG2"; }
    setStage("Sniper");
    try {
      return await executeBuy(tok, amountUSD, strat, "Compra manual de teste", sl, tp, ta, td, mh, spot);
    } finally { setStage("Idle"); }
  }

  async function simClose(posID) {
    var target = null;
    for (var i = 0; i < E.positions.length; i++) {
      if (E.positions[i].id === posID || (!posID && i === 0)) { target = E.positions[i]; break; }
    }
    if (!target) throw new Error("posição não encontrada");
    var spot = target.current_price;
    var tok = findToken(target.symbol);
    try { var pr = await getPrices([tok]); if (pr[target.symbol] > 0) spot = pr[target.symbol]; } catch (e) { /* ignore */ }
    setStage("Exit");
    try { return await executeClose(target.id, "MANUAL", spot); } finally { setStage("Idle"); }
  }

  function status() {
    var equity = E.cashUSD;
    var posOut = E.positions.map(function (p) { equity += p.qty * p.current_price; return Object.assign({}, p); });
    var pairsOut = tokensForUniverse(E.universe).map(function (t) {
      var cp = Object.assign({}, E.pairs[t.symbol]);
      cp.has_position = hasPosition(t.symbol);
      return cp;
    });
    var pnl = equity - E.startingUSD;
    return {
      running: E.running, universe: E.universe, mode: E.mode, sol_gate_ok: E.solGateOK, sol_gate_note: E.solGateNote,
      cash_usd: E.cashUSD, equity_usd: equity, starting_usd: E.startingUSD, total_pnl_usd: pnl,
      multiple: E.startingUSD > 0 ? equity / E.startingUSD : 1,
      session_start_ts: E.sessionStartTS, server_time_ts: nowUnix(), last_cycle_ts: E.lastCycleTS, cycle_count: E.cycleCount,
      active_stage: E.activeStage, connected: E.connected, last_error: E.lastError, banner: E.banner, counters: E.counters,
      pairs: pairsOut, positions: posOut, trades: E.trades.slice(), feed: E.feed.slice()
    };
  }

  // Loop de fundo (igual ao backgroundLoop do desktop)
  var lastMarketRefresh = Date.now();
  function tick() {
    if (E.running) {
      var interval = E.mode === "fast" ? 25 : (E.mode === "rg2" ? 120 : 60);
      if (nowUnix() - E.lastCycleTS >= interval) { runCycle(); lastMarketRefresh = Date.now(); }
    } else if (Date.now() - lastMarketRefresh >= 30000) {
      refreshPricesOnly();
      lastMarketRefresh = Date.now();
    }
  }

  var Engine = {
    E: E, status: status, start: start, stop: stop, setMode: setMode, setUniverse: setUniverse, reset: reset,
    simBuy: simBuy, simClose: simClose, runCycle: runCycle, refreshMarketOnly: refreshMarketOnly, refreshPricesOnly: refreshPricesOnly,
    loadState: loadState, saveState: saveState, tick: tick, setOnChange: function (fn) { onChange = fn; },
    // expostos para testes
    _test: {
      ALL_TOKENS: ALL_TOKENS, tokensForUniverse: tokensForUniverse, getPrices: getPrices, getRoundTripSpreadPct: getRoundTripSpreadPct,
      getBuyQuote: getBuyQuote, getSellQuote: getSellQuote, getCandles: getCandles, evaluateMemeSniper1h: evaluateMemeSniper1h,
      evaluateFast1m: evaluateFast1m, evaluateRG215m: evaluateRG215m, evaluateSolTrendGate: evaluateSolTrendGate,
      calcRSI: calcRSI, calcADX: calcADX, calcEMA: calcEMA, normalizeAndFillCandles: normalizeAndFillCandles,
      updatePositionsMark: updatePositionsMark, checkExits: checkExits, MAX_MEME_SPREAD_PCT: MAX_MEME_SPREAD_PCT
    }
  };
  if (typeof window !== "undefined") window.TraderBotEngine = Engine;
  if (typeof globalThis !== "undefined") globalThis.TraderBotEngine = Engine;

  // ---------------- Interface (render igual ao SolanaTrader-v2) ----------------
  var state = null;
  var selectedSymbol = "WIF";
  var userPinnedSymbol = false;
  var busy = false;

  function $(id) { return document.getElementById(id); }

  function showToast(msg) {
    var el = $("toast");
    el.textContent = msg;
    el.classList.add("show");
    clearTimeout(el._t);
    el._t = setTimeout(function () { el.classList.remove("show"); }, 2600);
  }

  function fmtPrice(px) {
    if (!px || !isFinite(px)) return "--";
    if (px >= 100) return "$" + px.toFixed(2);
    if (px >= 1) return "$" + px.toFixed(4);
    if (px >= 0.01) return "$" + px.toFixed(5);
    if (px >= 0.0001) return "$" + px.toFixed(6);
    return "$" + px.toFixed(8);
  }

  function fmtUSD(v, signed) {
    var n = Number(v || 0);
    var abs = Math.abs(n).toFixed(2);
    if (signed) return (n >= 0 ? "+$" : "-$") + abs;
    return (n < 0 ? "-$" : "$") + abs;
  }

  function fmtDuration(sec) {
    sec = Math.max(0, Math.floor(sec));
    var h = String(Math.floor(sec / 3600)).padStart(2, "0");
    var m = String(Math.floor((sec % 3600) / 60)).padStart(2, "0");
    var s = String(sec % 60).padStart(2, "0");
    return h + ":" + m + ":" + s;
  }

  function esc(str) {
    return String(str || "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function updateClock() {
    var now = new Date();
    $("clockTime").textContent = String(now.getHours()).padStart(2, "0") + ":" + String(now.getMinutes()).padStart(2, "0");
    if (state && state.session_start_ts) {
      $("sessionTimer").textContent = "sessão " + fmtDuration(Math.floor(Date.now() / 1000) - state.session_start_ts);
    }
  }

  function renderChart(pair, pos) {
    var wrap = $("chartWrap");
    var candles = (pair && pair.candles) ? pair.candles : [];
    if (!candles || candles.length < 2) {
      wrap.innerHTML = '<div style="display:flex;align-items:center;justify-content:center;height:100%;color:#5b6b7d;font-family:var(--mono);font-size:11px;">Carregando velas ao vivo...</div>';
      return;
    }

    var W = 490, H = 142, padL = 10, padR = 72, padT = 14, padB = 14;
    var vals = candles.map(function (c) { return c.close; });
    var minV = Math.min.apply(null, vals);
    var maxV = Math.max.apply(null, vals);
    if (pos) {
      minV = Math.min(minV, pos.stop_loss, pos.entry_price);
      maxV = Math.max(maxV, pos.entry_price);
      if (pos.take_profit > 0) maxV = Math.max(maxV, pos.take_profit);
    }
    var span = maxV - minV;
    if (span <= 0) span = Math.max(maxV * 0.005, 1e-8);
    minV -= span * 0.10;
    maxV += span * 0.10;

    function xOf(i) { return padL + (i / (candles.length - 1)) * (W - padL - padR); }
    function yOf(v) { return padT + (1 - (v - minV) / (maxV - minV)) * (H - padT - padB); }

    var isUp = vals[vals.length - 1] >= vals[0];
    var stroke = isUp ? "#00e676" : "#ef4444";
    var glow = isUp ? "rgba(0,230,118,0.22)" : "rgba(239,68,68,0.22)";

    var grid = "";
    for (var g = 0; g < 4; g++) {
      var gv = minV + (g / 3) * (maxV - minV);
      var gy = yOf(gv);
      grid += '<line x1="' + padL + '" y1="' + gy.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + gy.toFixed(1) + '" stroke="#121c27" stroke-width="1"/>';
      grid += '<text x="' + (W - padR + 5) + '" y="' + (gy + 3).toFixed(1) + '" fill="#5f7083" font-family="monospace" font-size="8.5">' + fmtPrice(gv) + '</text>';
    }

    var posLines = "";
    if (pos) {
      if (pos.take_profit > 0) {
        var yTP = yOf(pos.take_profit);
        posLines += '<line x1="' + padL + '" y1="' + yTP.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + yTP.toFixed(1) + '" stroke="#00e676" stroke-dasharray="4 3" stroke-width="1" opacity="0.8"/>';
        posLines += '<text x="' + (padL + 3) + '" y="' + (yTP - 3).toFixed(1) + '" fill="#00e676" font-family="monospace" font-size="8.5">TP ' + fmtPrice(pos.take_profit) + '</text>';
      }
      var yEN = yOf(pos.entry_price);
      var ySL = yOf(pos.stop_loss);
      posLines += '<line x1="' + padL + '" y1="' + yEN.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + yEN.toFixed(1) + '" stroke="#38bdf8" stroke-dasharray="3 3" stroke-width="1" opacity="0.75"/>';
      posLines += '<text x="' + (padL + 3) + '" y="' + (yEN - 3).toFixed(1) + '" fill="#38bdf8" font-family="monospace" font-size="8.5">ENT ' + fmtPrice(pos.entry_price) + '</text>';
      var slLabel = (pos.trailing_active ? "SL MÓVEL " : "SL ") + fmtPrice(pos.stop_loss);
      var slColor = pos.trailing_active ? "#00e676" : "#ef4444";
      posLines += '<line x1="' + padL + '" y1="' + ySL.toFixed(1) + '" x2="' + (W - padR) + '" y2="' + ySL.toFixed(1) + '" stroke="' + slColor + '" stroke-dasharray="4 3" stroke-width="1.2" opacity="0.85"/>';
      posLines += '<text x="' + (padL + 3) + '" y="' + (ySL + 10).toFixed(1) + '" fill="' + slColor + '" font-family="monospace" font-size="8.5">' + slLabel + '</text>';
    }

    var pts = [];
    var dots = "";
    for (var i = 0; i < vals.length; i++) {
      var x = xOf(i), y = yOf(vals[i]);
      pts.push(x.toFixed(1) + "," + y.toFixed(1));
      var dotColor = (i === 0 || vals[i] >= vals[i - 1]) ? "#00e676" : "#ef4444";
      var r = (i === vals.length - 1) ? 3.0 : 1.6;
      dots += '<circle cx="' + x.toFixed(1) + '" cy="' + y.toFixed(1) + '" r="' + r + '" fill="' + dotColor + '"/>';
    }
    var areaPts = pts.join(" ") + " " + xOf(vals.length - 1).toFixed(1) + "," + (H - padB) + " " + xOf(0).toFixed(1) + "," + (H - padB);

    wrap.innerHTML =
      '<svg viewBox="0 0 ' + W + ' ' + H + '" preserveAspectRatio="none">' +
        '<defs><linearGradient id="areaGrad" x1="0" y1="0" x2="0" y2="1">' +
          '<stop offset="0%" stop-color="' + glow + '"/>' +
          '<stop offset="100%" stop-color="rgba(0,0,0,0)"/>' +
        '</linearGradient></defs>' +
        grid +
        '<polygon points="' + areaPts + '" fill="url(#areaGrad)"/>' +
        '<polyline fill="none" stroke="' + stroke + '" stroke-width="1.8" points="' + pts.join(" ") + '"/>' +
        posLines +
        dots +
      '</svg>';
  }

  function render() {
    state = Engine.status();
    if (!state) return;

    $("pulseDot").className = "pulse-dot" + (state.running ? "" : " paused");
    var conn = $("connPill");
    if (state.connected) {
      conn.textContent = "● Jupiter";
      conn.className = "conn-pill";
    } else {
      conn.textContent = state.last_error ? "● Reconectando..." : "● Conectando...";
      conn.className = "conn-pill offline";
    }

    var btn = $("btnToggle");
    var badge = $("stateBadge");
    if (state.running) {
      btn.textContent = "⏸ Pausar bot";
      btn.className = "btn-main stop";
      badge.textContent = "OPERANDO";
      badge.className = "state-badge live";
    } else {
      btn.textContent = "▶ Iniciar bot";
      btn.className = "btn-main start";
      badge.textContent = "PAUSADO";
      badge.className = "state-badge";
    }

    var uBtns = $("univGroup").querySelectorAll("button[data-univ]");
    for (var u = 0; u < uBtns.length; u++) {
      var uv = uBtns[u].getAttribute("data-univ");
      uBtns[u].className = "seg-btn" + (uv === state.universe ? (uv === "memecoins" ? " meme-active" : " active") : "");
    }

    var mBtns = $("modeGroup").querySelectorAll("button[data-mode]");
    for (var m = 0; m < mBtns.length; m++) {
      var mv = mBtns[m].getAttribute("data-mode");
      mBtns[m].className = "seg-btn" + (mv === state.mode ? (mv === "meme_sniper" ? " meme-active" : " active") : "");
    }

    var eq = Number(state.equity_usd || 0);
    var pnl = Number(state.total_pnl_usd || 0);
    var mult = Number(state.multiple || 1);
    var balEl = $("heroBalance");
    balEl.textContent = fmtUSD(eq, false);
    balEl.className = "hero-balance" + (pnl > 0.005 ? " pos" : (pnl < -0.005 ? " neg" : ""));

    var activity = "pausado";
    if (state.positions && state.positions.length > 0) {
      activity = "segurando " + state.positions.map(function (p) { return "$" + p.symbol; }).join(", ");
    } else if (state.running) {
      activity = "escaneando " + (state.pairs ? state.pairs.length : 0) + " pares";
    }
    var pnlCls = pnl >= 0 ? "pos" : "neg";
    $("heroSub").innerHTML = '<span class="' + pnlCls + '">' + fmtUSD(pnl, true) + '</span> · ' + mult.toFixed(2) + 'x · ' + esc(activity);

    var pairs = state.pairs || [];
    var hasSelected = pairs.some(function (p) { return p.symbol === selectedSymbol; });
    if (!hasSelected && pairs.length > 0) {
      selectedSymbol = pairs[0].symbol;
      userPinnedSymbol = false;
    }
    if (!userPinnedSymbol && state.positions && state.positions.length > 0) {
      var heldInUniv = pairs.some(function (p) { return p.symbol === state.positions[0].symbol; });
      if (heldInUniv) selectedSymbol = state.positions[0].symbol;
    }

    var activePair = pairs[0] || null;
    var tabsHtml = "";
    for (var i = 0; i < pairs.length; i++) {
      var p = pairs[i];
      if (p.symbol === selectedSymbol) activePair = p;
      var cls = "pair-tab" + (p.symbol === selectedSymbol ? " active" : "") +
        (p.has_position ? " holding" : (p.spread_blocked && state.mode === "meme_sniper" ? " blocked" : ""));
      tabsHtml += '<button class="' + cls + '" data-sym="' + esc(p.symbol) + '">' +
        (p.has_position ? '<span class="hold-dot"></span>' : '') + '$' + esc(p.symbol) + '</button>';
    }
    $("pairTabs").innerHTML = tabsHtml;

    var openPosForPair = null;
    if (state.positions && activePair) {
      for (var j = 0; j < state.positions.length; j++) {
        if (state.positions[j].symbol === activePair.symbol) { openPosForPair = state.positions[j]; break; }
      }
    }

    if (activePair) {
      $("pairPrice").textContent = fmtPrice(activePair.price);
      var chg = Number(activePair.change_pct || 0);
      var dEl = $("pairDelta");
      dEl.textContent = (chg >= 0 ? "+" : "") + chg.toFixed(2) + "%";
      dEl.className = "pair-delta " + (chg >= 0 ? "pos" : "neg");
      $("pairRegime").textContent = activePair.regime + " · " + (activePair.signal_note || "");

      var rightParts = [];
      if (activePair.spread_pct > 0) {
        var spCls = activePair.spread_blocked ? "spread-tag hi" : "spread-tag";
        rightParts.push('<span class="' + spCls + '">spread ' + activePair.spread_pct.toFixed(2) + '%</span>');
      }
      if (state.mode === "meme_sniper" && state.sol_gate_note) {
        rightParts.push(esc(state.sol_gate_note));
      } else {
        var indText = "RSI " + (activePair.rsi ? activePair.rsi.toFixed(1) : "--");
        if (state.mode === "rg2") indText += " · ADX " + (activePair.adx ? activePair.adx.toFixed(1) : "--");
        rightParts.push(indText);
      }
      $("pairRightMeta").innerHTML = rightParts.join(" ");
      $("btnTestBuy").textContent = "⚡ Comprar $" + activePair.symbol;
    }

    renderChart(activePair, openPosForPair);

    var progFill = $("progFill");
    if (openPosForPair) {
      var sl = openPosForPair.stop_loss;
      var cur = openPosForPair.current_price || openPosForPair.entry_price;
      var pct = 50;
      if (openPosForPair.take_profit > sl) {
        pct = Math.max(0, Math.min(100, ((cur - sl) / (openPosForPair.take_profit - sl)) * 100));
        $("progLabel").textContent = "progresso alvo (SL → TP) · $" + openPosForPair.symbol;
      } else {
        var gainPct = openPosForPair.entry_price > 0 ? ((cur / openPosForPair.entry_price - 1) * 100) : 0;
        var act = openPosForPair.trail_act_pct || 4.0;
        pct = openPosForPair.trailing_active ? 100 : Math.max(0, Math.min(100, ((gainPct + 4.5) / (act + 4.5)) * 100));
        $("progLabel").textContent = openPosForPair.trailing_active
          ? "SL MÓVEL ATIVO · protegendo lucro ($" + openPosForPair.symbol + ")"
          : "progresso p/ ativar SL móvel (+" + act.toFixed(0) + "%) · $" + openPosForPair.symbol;
      }
      $("progPct").textContent = pct.toFixed(0) + "%";
      progFill.style.width = pct.toFixed(1) + "%";
      progFill.className = "prog-fill" + (openPosForPair.unrealized_usd < 0 ? " neg" : "");
    } else {
      var ready = activePair ? Number(activePair.readiness || 20) : 20;
      var tfLbl = state.mode === "fast" ? "1m" : (state.mode === "rg2" ? "15m" : "1h BO20");
      $("progLabel").textContent = "prontidão do sinal · " + tfLbl;
      $("progPct").textContent = ready.toFixed(0) + "%";
      progFill.style.width = ready.toFixed(1) + "%";
      progFill.className = "prog-fill";
    }

    var bEl = $("statusBanner");
    var ban = state.banner || { kind: "scan", text: "Scout · pronto" };
    bEl.textContent = ban.text || "Scout · pronto";
    bEl.className = "banner " + (ban.kind || "scan");

    var posHtml = "";
    var positions = state.positions || [];
    for (var k = 0; k < positions.length; k++) {
      var pos = positions[k];
      var uUsd = Number(pos.unrealized_usd || 0);
      var uPct = Number(pos.unrealized_pct || 0);
      var pCls = uUsd >= 0 ? "pos" : "neg";
      var trailBadge = "";
      if (pos.trail_act_pct > 0) {
        trailBadge = pos.trailing_active
          ? '<span class="trail-pill active">SL móvel ' + fmtPrice(pos.stop_loss) + '</span>'
          : '<span class="trail-pill">Trail +' + pos.trail_act_pct.toFixed(0) + '%</span>';
      }
      var tpText = pos.take_profit > 0 ? (" · TP " + fmtPrice(pos.take_profit)) : " · Sem teto";
      posHtml +=
        '<div class="pos-card ' + (uUsd < 0 ? "neg" : "") + '">' +
          '<div class="pos-left">' +
            '<div class="pos-title">$' + esc(pos.symbol) + ' · ' + fmtUSD(pos.cost_usd, false) + trailBadge + '</div>' +
            '<div class="pos-sub">Ent ' + fmtPrice(pos.entry_price) + ' · SL ' + fmtPrice(pos.stop_loss) + tpText + '</div>' +
          '</div>' +
          '<div class="pos-right">' +
            '<div class="pos-pnl ' + pCls + '">' + fmtUSD(uUsd, true) + '<br><span style="font-size:9.5px;">' + (uPct >= 0 ? "+" : "") + uPct.toFixed(2) + '%</span></div>' +
            '<button class="btn-close" data-close-id="' + esc(pos.id) + '">Fechar</button>' +
          '</div>' +
        '</div>';
    }
    if (state.trades && state.trades.length > 0) {
      posHtml += '<div class="trades-mini">';
      for (var t = 0; t < Math.min(3, state.trades.length); t++) {
        var tr = state.trades[t];
        posHtml += '<div class="trade-mini-row"><span>$' + esc(tr.symbol) + ' · ' + esc(tr.exit_reason) + '</span><span class="' +
          (tr.pnl_usd >= 0 ? "pos" : "neg") + '">' + fmtUSD(tr.pnl_usd, true) + ' (' + (tr.pnl_pct >= 0 ? "+" : "") + Number(tr.pnl_pct).toFixed(2) + '%)</span></div>';
      }
      posHtml += '</div>';
    }
    $("posStrip").innerHTML = posHtml;

    $("feedMeta").textContent = (state.cycle_count || 0) + " ciclos · " + (state.trades ? state.trades.length : 0) + " fechados";
    var feed = state.feed || [];
    if (feed.length === 0) {
      $("feedList").innerHTML = '<div style="color:#5b6b7d;font-family:var(--mono);font-size:10px;padding:10px 4px;text-align:center;">Toque em ▶ Iniciar bot ou ⚡ Comprar para ver eventos ao vivo.</div>';
    } else {
      var fHtml = "";
      for (var f = 0; f < Math.min(feed.length, 30); f++) {
        var ev = feed[f];
        var valCls = ev.tone === "green" ? "green" : (ev.tone === "red" ? "red" : "");
        fHtml +=
          '<div class="feed-row tone-' + esc(ev.tone || "gray") + '">' +
            '<span class="badge ' + esc(ev.badge) + '">' + esc(ev.badge) + '</span>' +
            '<span class="feed-sym">' + esc(ev.symbol) + '</span>' +
            '<span class="feed-detail">' + esc(ev.detail) + '</span>' +
            '<span class="feed-val ' + valCls + '">' + esc(ev.value) + '</span>' +
          '</div>';
      }
      $("feedList").innerHTML = fHtml;
    }

    var c = state.counters || {};
    $("kpiAnalyzed").textContent = String(c.analyzed || 0);
    $("kpiSkipped").textContent = String(c.skipped || 0);
    $("kpiBlocked").textContent = String(c.blocked || 0);
    $("kpiTrades").textContent = String(c.trades || 0);

    var activeStage = state.active_stage || "Idle";
    var stageEls = $("stagesBar").querySelectorAll(".stage-item");
    for (var s = 0; s < stageEls.length; s++) {
      var st = stageEls[s].getAttribute("data-stage");
      var isAct = (st === activeStage) || (state.running && activeStage === "Idle" && st === "Scout");
      stageEls[s].className = "stage-item" + (isAct ? " active" : "");
    }
  }

  var renderQueued = false;
  Engine.setOnChange(function () {
    if (renderQueued) return;
    renderQueued = true;
    setTimeout(function () { renderQueued = false; render(); }, 60);
  });

  $("btnToggle").addEventListener("click", function () {
    if (Engine.E.running) { Engine.stop(); showToast("Bot pausado"); }
    else { Engine.start(); showToast("Bot iniciado · operando automaticamente"); }
    render();
  });

  $("univGroup").addEventListener("click", function (ev) {
    var b = ev.target.closest("button[data-univ]");
    if (!b) return;
    userPinnedSymbol = false;
    Engine.setUniverse(b.getAttribute("data-univ"));
    render();
    showToast("Universo: " + b.textContent);
  });

  $("modeGroup").addEventListener("click", function (ev) {
    var b = ev.target.closest("button[data-mode]");
    if (!b) return;
    Engine.setMode(b.getAttribute("data-mode"));
    render();
    showToast("Estratégia: " + b.textContent);
  });

  $("btnTestBuy").addEventListener("click", async function () {
    if (busy) return;
    busy = true;
    $("btnTestBuy").disabled = true;
    try {
      await Engine.simBuy(selectedSymbol, 20);
      render();
      showToast("Compra simulada de $20 em $" + selectedSymbol + "!");
    } catch (e) {
      showToast("Erro: " + e.message);
    } finally {
      busy = false;
      $("btnTestBuy").disabled = false;
    }
  });

  $("btnReset").addEventListener("click", function () {
    if (busy) return;
    Engine.reset();
    userPinnedSymbol = false;
    render();
    showToast("Saldo resetado para $100.00");
  });

  $("pairTabs").addEventListener("click", function (ev) {
    var b = ev.target.closest("button[data-sym]");
    if (!b) return;
    selectedSymbol = b.getAttribute("data-sym");
    userPinnedSymbol = true;
    render();
  });

  $("posStrip").addEventListener("click", async function (ev) {
    var b = ev.target.closest("button[data-close-id]");
    if (!b || busy) return;
    var id = b.getAttribute("data-close-id");
    busy = true;
    b.disabled = true;
    try {
      var tr = await Engine.simClose(id);
      render();
      showToast("Posição $" + tr.symbol + " fechada (" + fmtUSD(tr.pnl_usd, true) + ")");
    } catch (e) {
      showToast("Erro: " + e.message);
    } finally {
      busy = false;
    }
  });

  // iOS: evita zoom por duplo toque / pinça
  document.addEventListener("gesturestart", function (e) { e.preventDefault(); });
  document.addEventListener("dblclick", function (e) { e.preventDefault(); });

  async function boot() {
    await Engine.loadState();
    render();
    updateClock();
    setInterval(updateClock, 1000);
    setInterval(render, 1000);
    setInterval(function () { Engine.tick(); }, 5000);
    Engine.refreshMarketOnly();
  }
  boot();
})();
