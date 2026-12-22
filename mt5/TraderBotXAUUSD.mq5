//+------------------------------------------------------------------+
//|                                            TraderBotXAUUSD.mq5   |
//|                       Trader Bot v3.3 — Ponte MetaTrader 5 (MT5) |
//|     https://github.com/vitoraugusto041910/trader-bot-ios         |
//+------------------------------------------------------------------+
#property copyright "Trader Bot v3.3"
#property link      "https://github.com/vitoraugusto041910/trader-bot-ios"
#property version   "3.31"

#include <Trade\Trade.mqh>

//--- Parâmetros configuráveis pelo usuário
input bool   DryRun          = true;                                   // Modo seguro: apenas registra sinais sem enviar ordens reais
input string BridgeURL       = "http://127.0.0.1:8787/api/mt5/signal"; // Endpoint local do Trader Bot Windows
input int    PollSeconds     = 10;                                     // Intervalo de consulta (segundos)
input double RiskPercent     = 1.0;                                    // Risco máximo por trade (% do saldo, usado se FixedLot == 0)
input double FixedLot        = 0.01;                                   // Lote fixo (0.01 micro-lote). Use 0 para calcular pelo RiskPercent
input double MaxDailyLossPct = 5.0;                                    // Trava de perda máxima diária (% do saldo inicial do dia; 0 = desliga)
input int    MaxSpreadPoints = 60;                                     // Spread máximo permitido em pontos da corretora
input ulong  MagicNumber     = 3102026;                                // Identificador único das ordens do Trader Bot
input int    MinScore        = 65;                                     // Nota mínima (0..100) exigida para abrir posição
input bool   AllowShort      = true;                                   // Permitir operações vendidas (SHORT)

CTrade trade;
string g_lastSignalId   = "";
int    g_dayOfYear      = -1;
double g_dayStartEquity = 0.0;

//+------------------------------------------------------------------+
//| Inicialização do Expert Advisor                                  |
//+------------------------------------------------------------------+
int OnInit()
{
   trade.SetExpertMagicNumber(MagicNumber);
   trade.SetDeviationInPoints(20);

   MqlDateTime dt;
   TimeCurrent(dt);
   g_dayOfYear      = dt.day_of_year;
   g_dayStartEquity = AccountInfoDouble(ACCOUNT_EQUITY);

   int interval = MathMax(3, PollSeconds);
   EventSetTimer(interval);

   PrintFormat("[TraderBot MT5 v3.3] Iniciado em %s | DryRun=%s | URL=%s | Poll=%ds | TravaDiaria=%.1f%%",
               _Symbol, DryRun ? "TRUE (somente log)" : "FALSE (ORDENS ATIVAS)", BridgeURL, interval, MaxDailyLossPct);
   return(INIT_SUCCEEDED);
}

//+------------------------------------------------------------------+
//| Encerramento                                                     |
//+------------------------------------------------------------------+
void OnDeinit(const int reason)
{
   EventKillTimer();
   Print("[TraderBot MT5 v3.3] Encerrado.");
}

//+------------------------------------------------------------------+
//| Verifica trava de perda máxima diária                            |
//+------------------------------------------------------------------+
bool IsDailyLossLocked()
{
   if(MaxDailyLossPct <= 0.0)
      return false;

   MqlDateTime dt;
   TimeCurrent(dt);
   double eq = AccountInfoDouble(ACCOUNT_EQUITY);
   if(dt.day_of_year != g_dayOfYear || g_dayStartEquity <= 0.0)
   {
      g_dayOfYear      = dt.day_of_year;
      g_dayStartEquity = eq;
      return false;
   }

   double ddPct = ((g_dayStartEquity - eq) / g_dayStartEquity) * 100.0;
   return (ddPct >= MaxDailyLossPct);
}

//+------------------------------------------------------------------+
//| Polling periódico da ponte local do Trader Bot                   |
//+------------------------------------------------------------------+
void OnTimer()
{
   char   post[];
   char   result[];
   string headers = "Accept: application/json\r\n";
   string resHeaders;

   ResetLastError();
   int code = WebRequest("GET", BridgeURL, headers, 4000, post, result, resHeaders);
   if(code == -1)
   {
      int err = GetLastError();
      if(err == 4014)
         Print("[TraderBot MT5] Adicione ", BridgeURL, " em Ferramentas -> Opções -> Expert Advisors -> Permitir WebRequest.");
      else
         PrintFormat("[TraderBot MT5] Erro WebRequest (%d). Verifique se o Trader Bot Windows está aberto.", err);
      return;
   }
   if(code != 200)
   {
      PrintFormat("[TraderBot MT5] HTTP %d ao consultar %s", code, BridgeURL);
      return;
   }

   string json = CharArrayToString(result, 0, WHOLE_ARRAY, CP_UTF8);
   ProcessSignalJSON(json);
}

//+------------------------------------------------------------------+
//| Interpreta o JSON do /api/mt5/signal e executa / loga            |
//+------------------------------------------------------------------+
void ProcessSignalJSON(const string json)
{
   string action   = JsonGetString(json, "action");
   string signalId = JsonGetString(json, "signal_id");
   string reason   = JsonGetString(json, "reason");
   string profile  = JsonGetString(json, "profile");
   int    score    = (int)JsonGetDouble(json, "score");
   double slPct    = JsonGetDouble(json, "sl_pct");
   double tpPct    = JsonGetDouble(json, "tp_pct");
   bool   fxClosed = JsonGetBool(json, "forex_closed");

   if(fxClosed)
      return;

   if(action == "" || action == "HOLD")
      return;

   if(signalId != "" && signalId == g_lastSignalId)
      return;

   // Verifica fechamento por sinal gráfico
   if(action == "CLOSE")
   {
      g_lastSignalId = signalId;
      if(DryRun)
      {
         PrintFormat("[TraderBot MT5][DRY-RUN] Sinal CLOSE recebido (%s) | motivo=%s", signalId, reason);
         return;
      }
      CloseBotPositions();
      return;
   }

   if(IsDailyLossLocked())
   {
      PrintFormat("[TraderBot MT5] Trava de perda diária atingida (%.1f%%). Novas ordens bloqueadas até amanhã.", MaxDailyLossPct);
      return;
   }

   if(score < MinScore)
      return;

   if(action == "SELL" && !AllowShort)
      return;

   // Evita abrir múltiplas posições simultâneas no mesmo símbolo
   if(HasOpenBotPosition())
      return;

   // Filtro de spread da corretora
   long spreadPts = SymbolInfoInteger(_Symbol, SYMBOL_SPREAD);
   if(MaxSpreadPoints > 0 && spreadPts > (long)MaxSpreadPoints)
   {
      PrintFormat("[TraderBot MT5] Spread atual (%I64d pts) acima do limite (%d pts). Sinal ignorado.", spreadPts, MaxSpreadPoints);
      return;
   }

   double ask = SymbolInfoDouble(_Symbol, SYMBOL_ASK);
   double bid = SymbolInfoDouble(_Symbol, SYMBOL_BID);
   if(ask <= 0.0 || bid <= 0.0)
      return;

   int    digits = (int)SymbolInfoInteger(_Symbol, SYMBOL_DIGITS);
   double slDist = (slPct > 0.0) ? (ask * slPct / 100.0) : (ask * 0.005);
   double tpDist = (tpPct > 0.0) ? (ask * tpPct / 100.0) : (slDist * 2.0);

   double lot = ComputeLotSize(slDist);
   g_lastSignalId = signalId;

   if(action == "BUY")
   {
      double sl = NormalizeDouble(ask - slDist, digits);
      double tp = NormalizeDouble(ask + tpDist, digits);
      if(DryRun)
      {
         PrintFormat("[TraderBot MT5][DRY-RUN] BUY %s | lote=%.2f | entry=%.2f | SL=%.2f | TP=%.2f | score=%d | perfil=%s | %s",
                     _Symbol, lot, ask, sl, tp, score, profile, reason);
         return;
      }
      if(!trade.Buy(lot, _Symbol, ask, sl, tp, "TraderBot LONG"))
         PrintFormat("[TraderBot MT5] Falha ao enviar BUY: retcode=%u", trade.ResultRetcode());
   }
   else if(action == "SELL")
   {
      double sl = NormalizeDouble(bid + slDist, digits);
      double tp = NormalizeDouble(bid - tpDist, digits);
      if(DryRun)
      {
         PrintFormat("[TraderBot MT5][DRY-RUN] SELL (SHORT) %s | lote=%.2f | entry=%.2f | SL=%.2f | TP=%.2f | score=%d | perfil=%s | %s",
                     _Symbol, lot, bid, sl, tp, score, profile, reason);
         return;
      }
      if(!trade.Sell(lot, _Symbol, bid, sl, tp, "TraderBot SHORT"))
         PrintFormat("[TraderBot MT5] Falha ao enviar SELL: retcode=%u", trade.ResultRetcode());
   }
}

//+------------------------------------------------------------------+
//| Cálculo seguro do lote                                           |
//+------------------------------------------------------------------+
double ComputeLotSize(const double slPriceDist)
{
   double minLot  = SymbolInfoDouble(_Symbol, SYMBOL_VOLUME_MIN);
   double maxLot  = SymbolInfoDouble(_Symbol, SYMBOL_VOLUME_MAX);
   double lotStep = SymbolInfoDouble(_Symbol, SYMBOL_VOLUME_STEP);
   if(lotStep <= 0.0) lotStep = 0.01;

   double lot = FixedLot;
   if(lot <= 0.0)
   {
      double balance   = AccountInfoDouble(ACCOUNT_BALANCE);
      double riskMoney = balance * (RiskPercent / 100.0);
      double tickSize  = SymbolInfoDouble(_Symbol, SYMBOL_TRADE_TICK_SIZE);
      double tickValue = SymbolInfoDouble(_Symbol, SYMBOL_TRADE_TICK_VALUE);
      if(tickSize > 0.0 && tickValue > 0.0 && slPriceDist > 0.0)
      {
         double riskPerLot = (slPriceDist / tickSize) * tickValue;
         if(riskPerLot > 0.0)
            lot = riskMoney / riskPerLot;
      }
      else
      {
         lot = minLot;
      }
   }

   lot = MathFloor(lot / lotStep) * lotStep;
   lot = MathMax(minLot, MathMin(maxLot, lot));
   return NormalizeDouble(lot, 2);
}

//+------------------------------------------------------------------+
//| Verifica / fecha posições abertas pelo MagicNumber               |
//+------------------------------------------------------------------+
bool HasOpenBotPosition()
{
   for(int i = PositionsTotal() - 1; i >= 0; i--)
   {
      if(PositionGetSymbol(i) == _Symbol && PositionGetInteger(POSITION_MAGIC) == (long)MagicNumber)
         return true;
   }
   return false;
}

void CloseBotPositions()
{
   for(int i = PositionsTotal() - 1; i >= 0; i--)
   {
      if(PositionGetSymbol(i) == _Symbol && PositionGetInteger(POSITION_MAGIC) == (long)MagicNumber)
      {
         ulong ticket = (ulong)PositionGetInteger(POSITION_TICKET);
         if(!trade.PositionClose(ticket))
            PrintFormat("[TraderBot MT5] Falha ao fechar posição #%I64u: retcode=%u", ticket, trade.ResultRetcode());
      }
   }
}

//+------------------------------------------------------------------+
//| Helpers leves de parsing JSON                                    |
//+------------------------------------------------------------------+
string JsonGetString(const string json, const string key)
{
   string needle = "\"" + key + "\":\"";
   int pos = StringFind(json, needle);
   if(pos < 0) return "";
   int start = pos + StringLen(needle);
   int end   = StringFind(json, "\"", start);
   if(end < 0) return "";
   return StringSubstr(json, start, end - start);
}

double JsonGetDouble(const string json, const string key)
{
   string needle = "\"" + key + "\":";
   int pos = StringFind(json, needle);
   if(pos < 0) return 0.0;
   int start = pos + StringLen(needle);
   int end   = start;
   int len   = StringLen(json);
   while(end < len)
   {
      ushort ch = StringGetCharacter(json, end);
      if((ch >= '0' && ch <= '9') || ch == '.' || ch == '-')
         end++;
      else
         break;
   }
   if(end == start) return 0.0;
   return StringToDouble(StringSubstr(json, start, end - start));
}

bool JsonGetBool(const string json, const string key)
{
   string needle = "\"" + key + "\":";
   int pos = StringFind(json, needle);
   if(pos < 0) return false;
   int start = pos + StringLen(needle);
   return StringSubstr(json, start, 4) == "true";
}
//+------------------------------------------------------------------+
