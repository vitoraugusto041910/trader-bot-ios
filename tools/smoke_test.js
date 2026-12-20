// Teste do motor JS embutido no TraderBot/Resources/index.html com proxy nativeFetch simulado -> rede real.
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
        const r = await fetch(msg.url, { headers: { Accept: "application/json", "User-Agent": "TraderBot-iOS/1.0" } });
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
function check(name, cond, info) { results.push({ name, ok: !!cond, info }); console.log((cond ? "PASS" : "FAIL") + " · " + name + (info !== undefined ? " · " + JSON.stringify(info) : "")); }

(async () => {
  const store = {};
  const { Engine, calls } = makeEnv(store);
  const T = Engine._test;
  await sleep(200);

  // 1. Preços Jupiter Price v3 via nativeFetch
  const prices = await T.getPrices(T.ALL_TOKENS);
  check("Jupiter Price v3 (9 tokens) via nativeFetch", Object.keys(prices).length >= 8 && prices.WIF > 0, prices);

  // 2. Spread ida-e-volta via Jupiter Quote v1
  const spreads = {};
  for (const tok of T.tokensForUniverse("memecoins")) {
    try { spreads[tok.symbol] = +(await T.getRoundTripSpreadPct(tok)).toFixed(3); } catch (e) { spreads[tok.symbol] = "erro: " + e.message; }
  }
  check("Spread ida-e-volta Jupiter Quote v1 (memecoins)", Object.values(spreads).every((v) => typeof v === "number"), spreads);
  check("WIF cotação ao vivo com spread numérico", typeof spreads.WIF === "number" && prices.WIF > 0, { WIF: prices.WIF, spread: spreads.WIF });

  // 3. Velas GeckoTerminal + sinais Meme Sniper 1h
  const solTok = T.ALL_TOKENS.find((t) => t.symbol === "SOL");
  const sol1h = await T.getCandles(solTok.pool, "1h", 60);
  const gate = T.evaluateSolTrendGate(sol1h);
  check("SOL 1h velas + gate de tendência", sol1h.length >= 21, { n: sol1h.length, gate });
  const signals = {};
  for (const tok of T.tokensForUniverse("memecoins")) {
    const c = await T.getCandles(tok.pool, "1h", 72);
    const ev = T.evaluateMemeSniper1h(c, gate.ok);
    signals[tok.symbol] = { n: c.length, buy: ev.should_buy, reason: ev.reason, sl: ev.sl_pct, trail: ev.trail_act_pct + "/" + ev.trail_dist_pct, maxHold: ev.max_hold_min };
  }
  check("Meme Sniper 1h calcula sinais nas 6 memecoins", Object.values(signals).every((s) => s.n >= 25 && s.sl === 4.5 && s.maxHold === 2880), signals);

  // 4. Sinal sintético de rompimento
  const base = [];
  for (let i = 0; i < 40; i++) base.push({ ts: i * 3600, open: 1, high: 1.01, low: 0.99, close: 1, volume: 100 });
  base.push({ ts: 41 * 3600, open: 1, high: 1.06, low: 1, close: 1.05, volume: 300 });
  const syn = T.evaluateMemeSniper1h(base, true);
  const synBlocked = T.evaluateMemeSniper1h(base, false);
  check("Rompimento 20h + vol 3x => compra (gate SOL ok)", syn.should_buy === true, syn.reason);
  check("Mesmo rompimento com gate SOL fechado => sem compra", synBlocked.should_buy === false, synBlocked.reason);

  // 5. Ciclo completo Meme Sniper (memecoins) — spread filter
  Engine.reset();
  Engine.start();
  for (let i = 0; i < 240 && (Engine.E.busyCycle || Engine.E.cycleCount < 1); i++) await sleep(500);
  await sleep(500);
  let st = Engine.status();
  const blockedPairs = st.pairs.filter((p) => p.spread_blocked).map((p) => p.symbol + " " + p.spread_pct.toFixed(2) + "%");
  const filterFeed = st.feed.filter((f) => f.badge === "FILTER").map((f) => f.symbol + " " + f.detail);
  check("Ciclo Meme Sniper executou", st.cycle_count >= 1, { cycles: st.cycle_count, analyzed: st.counters.analyzed, skipped: st.counters.skipped, blocked: st.counters.blocked, positions: st.positions.map((p) => p.symbol) });
  console.log("   pares bloqueados por spread:", JSON.stringify(blockedPairs), "| feed FILTER:", JSON.stringify(filterFeed));
  const high = Object.entries(spreads).filter(([k, v]) => typeof v === "number" && v > 0.30).map(([k]) => k);
  check("Filtro de spread bloqueia exatamente os pares com spread > 0,30%", high.every((s) => blockedPairs.some((b) => b.startsWith(s + " "))) && blockedPairs.every((b) => high.includes(b.split(" ")[0])), { highSpreadNow: high, blockedPairs });
  Engine.stop();

  // 6. Compra/venda manual simulada com cotação real WIF
  const pos = await Engine.simBuy("WIF", 20);
  check("Compra simulada WIF $20 com cotação real", pos && pos.qty > 0 && pos.entry_price > 0 && Math.abs(pos.stop_loss / pos.entry_price - 0.955) < 1e-6, { entry: pos.entry_price, qty: pos.qty, sl: pos.stop_loss, route: pos.route, fallback: /fallback/.test(pos.route) });
  // trailing stop: pico +5%
  Engine.E.positions[0].current_price = pos.entry_price;
  T.updatePositionsMark({ WIF: pos.entry_price * 1.05 });
  const p1 = Engine.E.positions[0];
  check("SL móvel ativa em +5% (pico) e fica 3% abaixo do pico", p1.trailing_active && Math.abs(p1.stop_loss / (pos.entry_price * 1.05) - 0.97) < 1e-6, { sl: p1.stop_loss, peak: p1.peak_price });
  const tr = await Engine.simClose(pos.id);
  st = Engine.status();
  check("Fechamento manual WIF com cotação real", tr && tr.symbol === "WIF" && st.positions.length === 0, { exit: tr.exit_price, pnl: +tr.pnl_usd.toFixed(4), cash: +st.cash_usd.toFixed(4), route: tr.route });

  // 7. Modos Rápido 1m e RG2 15m
  Engine.setMode("fast");
  await sleep(100);
  for (let i = 0; i < 240 && (Engine.E.busyCycle || Engine.E.cycleCount < 1); i++) await sleep(500);
  const fastTok = T.ALL_TOKENS.find((t) => t.symbol === "BONK");
  const c1m = await T.getCandles(fastTok.pool, "1m", 90);
  const closed1m = T.closedCandles(c1m, 60, Math.floor(Date.now() / 1000));
  const f = T.evaluateFast1m(closed1m);
  check("Rápido (1m) v2.2: velas 1m fechadas + SL 1.2 / TP 1.8 / trail 1.1-0.55 / 30 min", c1m.length >= 18 && closed1m.length >= c1m.length - 1 && f.sl_pct === 1.2 && f.tp_pct === 1.8 && f.trail_act_pct === 1.1 && f.trail_dist_pct === 0.55 && f.max_hold_min === 30, { n: c1m.length, closed: closed1m.length, regime: f.regime, reason: f.reason });
  let rg2Rejected = false; try { Engine.setMode("rg2"); } catch (e) { rg2Rejected = true; }
  check("Modo legado rg2 rejeitado; fast é modo válido", rg2Rejected && Engine.status().mode === "fast", { mode: Engine.status().mode });
  await sleep(100);
  for (let i = 0; i < 240 && Engine.E.busyCycle; i++) await sleep(500);
  const stF = Engine.status();
  const blockedF = stF.pairs.filter((p) => p.spread_blocked).map((p) => p.symbol + " " + p.spread_pct.toFixed(2) + "%");
  const highF = stF.pairs.filter((p) => p.spread_pct > 0.25).map((p) => p.symbol + " " + p.spread_pct.toFixed(2) + "%");
  check("Rápido (1m): spread > 0,25% => Spread Alto", JSON.stringify(blockedF) === JSON.stringify(highF) && stF.pairs.filter((p) => p.spread_blocked).every((p) => p.regime === "Spread Alto"), { blocked: blockedF, high: highF });
  check("Universos: memecoins=6, majors=4, todos=9", T.tokensForUniverse("memecoins").length === 6 && T.tokensForUniverse("majors").length === 4 && T.tokensForUniverse("all").length === 9);

  // 8. Persistência via nativeStore (UserDefaults simulado)
  Engine.saveState();
  await sleep(100);
  const saved = JSON.parse(store.trader_bot_state_v1 || "null");
  check("Estado salvo em trader_bot_state_v1", saved && saved.trades.length >= 1 && saved.mode === "fast", saved && { cash: saved.cash_usd, trades: saved.trades.length, mode: saved.mode });
  const env2 = makeEnv(store);
  await sleep(400);
  const st2 = env2.Engine.status();
  check("Reabrir app restaura saldo/trades/modo e fica PAUSADO", st2.trades.length === saved.trades.length && st2.mode === "fast" && st2.running === false && Math.abs(st2.cash_usd - saved.cash_usd) < 1e-9, { trades: st2.trades.length, mode: st2.mode, running: st2.running });

  const nativeCalls = calls.filter((c) => /^https:/.test(c));
  check("Todas as chamadas HTTP passaram pelo nativeFetch", nativeCalls.length > 10, { count: nativeCalls.length, hosts: [...new Set(nativeCalls.map((u) => new URL(u).host))] });
  check("Keep-awake nativo acionado ao iniciar/pausar", calls.includes("keepAwake:true") && calls.includes("keepAwake:false"));

  // 7b. v2.3: perfis de risco Conservador / Mediano / Arriscado
  Engine.stop();
  const profTable = {};
  for (const pid of ["conservative", "medium", "aggressive"]) {
    const p = T.profileFor(pid);
    profTable[pid] = { size: p.size_pct, max: p.max_open, spread: p.spread_1h + "/" + p.spread_short, sniperSL: p.sniper_sl, bounceRSI: p.bounce_rsi, fastRSI: p.fast_rsi };
  }
  check("Tabela dos 3 perfis (mão 15/20/30%, máx 1/2/3 pos, spread)",
    profTable.conservative.size === 15 && profTable.conservative.max === 1 && profTable.conservative.spread === "0.25/0.2" &&
    profTable.medium.size === 20 && profTable.medium.max === 2 && profTable.medium.spread === "0.3/0.25" &&
    profTable.aggressive.size === 30 && profTable.aggressive.max === 3 && profTable.aggressive.spread === "0.35/0.3",
    profTable);
  Engine.reset();
  check("Perfil padrão = Mediano", Engine.status().profile === "medium", Engine.status().profile);
  let badProfile = false; try { Engine.setProfile("yolo"); } catch (e) { badProfile = true; }
  check("Perfil inválido rejeitado", badProfile && Engine.status().profile === "medium");
  const manual = {};
  for (const pid of ["conservative", "medium", "aggressive"]) {
    Engine.reset();
    Engine.setProfile(pid);
    try {
      const mp = await Engine.simBuy("WIF");
      manual[pid] = { cost: +mp.cost_usd.toFixed(2), tag: mp.strategy, slPct: +((1 - mp.stop_loss / mp.entry_price) * 100).toFixed(2) };
      await Engine.simClose(mp.id);
    } catch (e) { manual[pid] = "erro: " + e.message; }
  }
  const expSize = { conservative: 15, medium: 20, aggressive: 30 };
  const expSL = { conservative: 3.5, medium: 4.5, aggressive: 6.0 };
  check("Compra manual usa a mão do perfil (15/20/30% de $100) e SL do perfil",
    ["conservative", "medium", "aggressive"].every((pid) => typeof manual[pid] === "object" && Math.abs(manual[pid].cost - expSize[pid]) < 0.01 && Math.abs(manual[pid].slPct - expSL[pid]) < 0.01 && / · (Cons\.|Med\.|Arrisc\.)$/.test(manual[pid].tag)),
    manual);
  // posições abertas não mudam ao trocar de perfil
  Engine.reset(); Engine.setProfile("medium");
  let keep = null;
  try {
    const kp = await Engine.simBuy("WIF");
    const before = JSON.stringify({ sl: kp.stop_loss, tag: kp.strategy, mh: kp.max_hold_min });
    Engine.setProfile("aggressive");
    const after = Engine.E.positions[0];
    keep = { before: JSON.parse(before), after: { sl: after.stop_loss, tag: after.strategy, mh: after.max_hold_min }, profile: Engine.status().profile };
    await Engine.simClose(after.id);
  } catch (e) { keep = "erro: " + e.message; }
  check("Trocar perfil mantém SL/tag/tempo das posições abertas", typeof keep === "object" && JSON.stringify(keep.before) === JSON.stringify(keep.after) && keep.profile === "aggressive", keep);
  Engine.reset(); Engine.setProfile("aggressive"); Engine.saveState();
  await sleep(100);
  const savedProf = JSON.parse(store.trader_bot_state_v1 || "null");
  const envP = makeEnv(store); await sleep(400);
  check("Perfil persistido em UserDefaults e restaurado ao reabrir", savedProf && savedProf.profile === "aggressive" && envP.Engine.status().profile === "aggressive", savedProf && savedProf.profile);
  Engine.setProfile("medium");
  const failed = results.filter((r) => !r.ok).length;
  console.log("\nRESULTADO: " + (results.length - failed) + "/" + results.length + " OK");
  process.exit(failed ? 1 : 0);
})().catch((e) => { console.error("ERRO NO TESTE:", e); process.exit(2); });
