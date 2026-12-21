// Smoke test v3.0.0 do motor JS embutido no TraderBot/Resources/index.html (Análise Gráfica 1h·15m·5m)
const fs = require("fs");
const vm = require("vm");
const html = fs.readFileSync(__dirname + "/../TraderBot/Resources/index.html", "utf8");
const src = html.match(/<script>([\s\S]*?)<\/script>/)[1];

function makeEnv(store) {
  const calls = [];
  const handlers = {
    nativeFetch: { postMessage: async (msg) => {
      calls.push(msg.url);
      try {
        const r = await fetch(msg.url, { headers: { Accept: "application/json", "User-Agent": "TraderBot-iOS/3.0" } });
        const body = await r.text();
        setTimeout(() => ctx.window.__nativeResolve(msg.id, true, { status: r.status, body }), 0);
      } catch (e) { setTimeout(() => ctx.window.__nativeResolve(msg.id, false, e.message), 0); }
    } },
    nativeStore: { postMessage: async (msg) => {
      let v = null;
      if (msg.op === "load") v = store[msg.key] || null;
      if (msg.op === "save") store[msg.key] = msg.value;
      setTimeout(() => ctx.window.__nativeResolve(msg.id, true, { value: v }), 0);
    } },
    nativeKeepAwake: { postMessage: (msg) => { calls.push("keepAwake:" + msg.enabled); } },
  };
  const el = () => ({ textContent: "", innerHTML: "", className: "", style: {}, classList: { add() {}, remove() {} },
    addEventListener() {}, querySelectorAll() { return []; }, setAttribute() {}, disabled: false });
  const els = {};
  const document = { getElementById: (id) => (els[id] ||= el()), addEventListener() {} };
  const ctx = { console, setTimeout, clearTimeout, setInterval: () => 0, fetch, URL, Promise, Date, Math, JSON, document };
  ctx.window = ctx; ctx.globalThis = ctx;
  ctx.window.webkit = { messageHandlers: handlers };
  vm.createContext(ctx);
  vm.runInContext(src, ctx, { filename: "index.html<script>" });
  return { ctx, calls, Engine: ctx.window.TraderBotEngine };
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const results = [];
function check(name, cond, info) {
  results.push({ name, ok: !!cond, info });
  console.log((cond ? "PASS" : "FAIL") + " · " + name + (info !== undefined ? " · " + JSON.stringify(info) : ""));
}

(async () => {
  const store = {};
  const { Engine } = makeEnv(store);
  const T = Engine._test;
  await sleep(200);

  // 1. Preços Jupiter Price v3 via nativeFetch
  const prices = await T.getPrices(T.ALL_TOKENS);
  check("Jupiter Price v3 (9 tokens) via nativeFetch", Object.keys(prices).length >= 8 && prices.WIF > 0, { count: Object.keys(prices).length, WIF: prices.WIF, SOL: prices.SOL });

  // 2. Spread ida-e-volta Jupiter Quote v1
  const wifTok = T.ALL_TOKENS.find((t) => t.symbol === "WIF");
  const solTok = T.ALL_TOKENS.find((t) => t.symbol === "SOL");
  const wifSpread = +(await T.getRoundTripSpreadPct(wifTok)).toFixed(3);
  const solSpread = +(await T.getRoundTripSpreadPct(solTok)).toFixed(3);
  check("Spread ida-e-volta Jupiter Quote v1 (WIF & SOL)", typeof wifSpread === "number" && typeof solSpread === "number", { WIF: wifSpread, SOL: solSpread });

  // 3. Análise Gráfica ao vivo (1h + 15m + 5m fechadas)
  const now = Math.floor(Date.now() / 1000);
  const c1h = await T.getCandles(wifTok.pool, "1h", 72);
  const c15 = await T.getCandles(wifTok.pool, "15m", 72);
  const c5 = await T.getCandles(wifTok.pool, "5m", 72);
  const anWif = T.analyzeChart(c1h, c15, c5, now, wifSpread, true, T.profileFor("medium"), false, 0);
  check("Análise Gráfica WIF ao vivo (1h+15m+5m)",
    anWif.score >= 0 && anWif.score <= 100 && ["COMPRAR", "AGUARDAR", "EVITAR"].includes(anWif.verdict) && anWif.support > 0 && anWif.resistance > 0 && anWif.reason.length > 5,
    { verdict: anWif.verdict, score: anWif.score, t1h: anWif.trend_1h, t15m: anWif.structure_15m, pat: anWif.pattern, rr: anWif.rr_ratio });

  // 4. Perfis de risco v3.0
  check("Perfis v3.0 (Conservador ≥74, Mediano ≥65, Arriscado ≥56)",
    T.RISK_PROFILES.conservative.min_buy_score === 74 &&
    T.RISK_PROFILES.medium.min_buy_score === 65 &&
    T.RISK_PROFILES.aggressive.min_buy_score === 56,
    { cons: T.RISK_PROFILES.conservative.min_buy_score, med: T.RISK_PROFILES.medium.min_buy_score, agg: T.RISK_PROFILES.aggressive.min_buy_score });

  // 5. Compra manual + fechamento com saldo customizado $1000 (Arriscado = $300)
  Engine.setStartingBalance(1000);
  Engine.setProfile("aggressive");
  const bp = await Engine.simBuy("WIF");
  const tr = await Engine.simClose(bp.id);
  check("Compra e venda manual com saldo $1000 + Arriscado ($300)", bp.cost_usd === 300 && tr.symbol === "WIF", { cost: bp.cost_usd, pnl: +tr.pnl_usd.toFixed(4) });

  // 6. Migração de estado legado v2.4 (mode: "fast", strategy: "Rápido (1m)") -> v3.0 (mode: "chart")
  const envMig = makeEnv({
    trader_bot_state_v1: JSON.stringify({
      cash_usd: 950, starting_usd: 1000, universe: "all", mode: "fast", strategy: "Rápido (1m)", profile: "conservative", version: 2
    })
  });
  await sleep(300);
  const stMig = envMig.Engine.status();
  check("Migração estado legado v2 -> v3.0 preserva saldo e perfil",
    stMig.mode === "chart" && stMig.starting_usd === 1000 && stMig.cash_usd === 950 && stMig.profile === "conservative",
    { mode: stMig.mode, start: stMig.starting_usd, cash: stMig.cash_usd, profile: stMig.profile });

  // 7. Resetar mantém saldo customizado
  envMig.Engine.reset();
  check("Resetar mantém saldo fictício escolhido ($1000)", envMig.Engine.status().cash_usd === 1000, envMig.Engine.status().cash_usd);

  const failed = results.filter((r) => !r.ok).length;
  console.log("\nRESULTADO: " + (results.length - failed) + "/" + results.length + " OK");
  process.exit(failed ? 1 : 0);
})().catch((e) => { console.error("ERRO NO TESTE:", e); process.exit(2); });
