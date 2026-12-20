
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
</script>
</body>
</html>
