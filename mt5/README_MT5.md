# Ponte MetaTrader 5 (MT5) — Trader Bot v3.1 (`XAUUSD`)

Este diretório contém o Expert Advisor (**`TraderBotXAUUSD.mq5`**) pronto para conectar o **Trader Bot (Windows)** ao **MetaTrader 5** para operar **Ouro (`XAUUSD`)** comprado (**LONG**) e vendido (**SHORT**) usando o mesmo motor de Análise Gráfica.

> ⚠️ **Regra de ouro:** o EA vem configurado de fábrica com **`DryRun = true`** (modo seguro, apenas registra os sinais no diário sem enviar ordens). Sempre teste primeiro em uma **Conta Demo** da sua corretora antes de pensar em usar dinheiro real.

---

## Como instalar no MetaTrader 5 (passo a passo)

1. **Abra o Trader Bot no Windows** e selecione a aba **`Ouro (XAU)`**.
   - Por padrão, a ponte local sobe automaticamente em:
     `http://127.0.0.1:8787/api/mt5/signal`
   - Você pode conferir o status da ponte no próprio app (faixa **Ponte MT5**).

2. **Copie o arquivo `.mq5` para o MetaTrader 5:**
   - No MT5, clique em **Arquivo → Abrir Pasta de Dados** (`File → Open Data Folder`).
   - Entre em `MQL5\Experts\` e cole o arquivo `TraderBotXAUUSD.mq5`.

3. **Compile o EA no MetaEditor:**
   - No MT5, aperte **`F4`** para abrir o MetaEditor.
   - Abra `Experts\TraderBotXAUUSD.mq5` e clique em **Compilar (`F7`)** — deve compilar com **0 erros**.

4. **Libere a URL local no MT5 (obrigatório):**
   - No MT5, vá em **Ferramentas → Opções → Expert Advisors**.
   - Marque **Permitir negociação algorítmica** (`Allow Algo Trading`).
   - Marque **Permitir WebRequest para os URLs listados** e adicione:
     `http://127.0.0.1:8787`
   - Clique em **OK**.

5. **Anexe ao gráfico `XAUUSD`:**
   - Abra um gráfico de **`XAUUSD`** (qualquer timeframe, recomendado `M15`) na sua **Conta Demo**.
   - Arraste **`TraderBotXAUUSD`** do Navegador para o gráfico.
   - Deixe **`DryRun = true`** primeiro e acompanhe a aba **Experts** para ver os sinais chegando ao vivo.
   - Quando confirmar que os sinais e o spread estão certinhos na Conta Demo, troque para **`DryRun = false`** com lote pequeno (`FixedLot = 0.01` ou `RiskPercent = 1.0`).

---

## Endpoints HTTP locais (Windows)

- **`GET http://127.0.0.1:8787/api/mt5/signal`** — último sinal calculado para `XAUUSD` (`BUY`, `SELL`, `CLOSE` ou `HOLD`, com `score`, `entry`, `stop_loss`, `take_profit`, `reason` e `signal_id`).
- **`GET http://127.0.0.1:8787/api/mt5/status`** — status da ponte, perfil ativo e se o mercado Forex está fechado (fim de semana).
