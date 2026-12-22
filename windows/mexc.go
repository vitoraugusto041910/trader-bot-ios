package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// v3.4.0: execução direta na MEXC Futuros (XAU_USDT / XAUT_USDT, até 1000x).
// Base REST oficial: https://api.mexc.com (migração de contract.mexc.com).
const (
	MEXCDefaultBaseURL = "https://api.mexc.com"
	MEXCDefaultSymbol  = "XAU_USDT"
	MEXCDefaultMargin  = 30.0
	MEXCDefaultMaxLoss = 5.0
	MEXCRecvWindow     = "10000"
	mexcLogCap         = 20
)

type MEXCConfig struct {
	APIKey          string  `json:"api_key"`
	SecretKey       string  `json:"secret_key"`
	Symbol          string  `json:"symbol"`
	LiveEnabled     bool    `json:"live_enabled"`
	MarginPct       float64 `json:"margin_pct"`
	MaxDailyLossPct float64 `json:"max_daily_loss_pct"`
}

type MEXCLogEntry struct {
	TS      int64  `json:"ts"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

type MEXCPosition struct {
	PositionID   int64   `json:"position_id"`
	Symbol       string  `json:"symbol"`
	PositionType int     `json:"position_type"` // 1 LONG, 2 SHORT
	OpenType     int     `json:"open_type"`
	HoldVol      float64 `json:"hold_vol"`
	Leverage     int     `json:"leverage"`
	HoldAvgPrice float64 `json:"hold_avg_price"`
}

type MEXCOrderResult struct {
	OrderID       string  `json:"order_id"`
	Symbol        string  `json:"symbol"`
	Side          string  `json:"side"`
	Vol           int     `json:"vol"`
	Leverage      int     `json:"leverage"`
	Price         float64 `json:"price"`
	MarginUSDT    float64 `json:"margin_usdt"`
	StopLossPrice float64 `json:"stop_loss_price"`
	TakeProfit    float64 `json:"take_profit_price"`
	OpenType      int     `json:"open_type"`
}

// MEXCStatus is the public view. SecretKey is never included.
type MEXCStatus struct {
	Configured    bool           `json:"configured"`
	LiveEnabled   bool           `json:"live_enabled"`
	Symbol        string         `json:"symbol"`
	Connected     bool           `json:"connected"`
	AvailableUSDT float64        `json:"available_usdt"`
	EquityUSDT    float64        `json:"equity_usdt"`
	OpenPositions int            `json:"open_positions"`
	LastError     string         `json:"last_error,omitempty"`
	LastSyncAt    int64          `json:"last_sync_at,omitempty"`
	HasSecret     bool           `json:"has_secret"`
	APIKeyTail    string         `json:"api_key_tail,omitempty"`
	MarginPct     float64        `json:"margin_pct"`
	MaxDailyLoss  float64        `json:"max_daily_loss_pct"`
	Logs          []MEXCLogEntry `json:"logs"`
}

type MEXCClient struct {
	BaseURL    string
	HTTPClient *http.Client
	APIKey     string
	SecretKey  string
}

func NewMEXCClient(apiKey, secret string) *MEXCClient {
	return &MEXCClient{
		BaseURL: MEXCDefaultBaseURL,
		HTTPClient: &http.Client{
			Timeout: 12 * time.Second,
		},
		APIKey:    apiKey,
		SecretKey: secret,
	}
}

func normalizeMEXCConfig(c MEXCConfig) MEXCConfig {
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.SecretKey = strings.TrimSpace(c.SecretKey)
	sym := strings.ToUpper(strings.TrimSpace(c.Symbol))
	if sym != "XAUT_USDT" {
		sym = MEXCDefaultSymbol
	}
	c.Symbol = sym
	if c.MarginPct <= 0 {
		c.MarginPct = MEXCDefaultMargin
	}
	if c.MarginPct > 100 {
		c.MarginPct = 100
	}
	if c.MaxDailyLossPct <= 0 {
		c.MaxDailyLossPct = MEXCDefaultMaxLoss
	}
	if c.MaxDailyLossPct > 100 {
		c.MaxDailyLossPct = 100
	}
	return c
}

func maskAPIKeyTail(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return key
	}
	return key[len(key)-4:]
}

// Sign implements MEXC Contract V1: hex(HMAC_SHA256(secret, apiKey + reqTime + paramString)).
func (c *MEXCClient) Sign(method, reqTime, paramString string) string {
	_ = method
	mac := hmac.New(sha256.New, []byte(c.SecretKey))
	_, _ = mac.Write([]byte(c.APIKey + reqTime + paramString))
	return hex.EncodeToString(mac.Sum(nil))
}

func mexcQueryString(params map[string]string) string {
	if len(params) == 0 {
		return ""
	}
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(params[k]))
	}
	return strings.Join(parts, "&")
}

func (c *MEXCClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 12 * time.Second}
}

func (c *MEXCClient) base() string {
	if strings.TrimSpace(c.BaseURL) == "" {
		return MEXCDefaultBaseURL
	}
	return strings.TrimRight(c.BaseURL, "/")
}

type mexcEnvelope struct {
	Success bool            `json:"success"`
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func mexcHumanError(code int, msg string) string {
	msg = strings.TrimSpace(msg)
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "insufficient") || strings.Contains(low, "balance") || code == 2005 || code == 2011:
		return "Saldo USDT insuficiente na MEXC para abrir esta posição."
	case strings.Contains(low, "permission") || strings.Contains(low, "not allowed") || strings.Contains(low, "api") && strings.Contains(low, "disable") || code == 401 || code == 402:
		if msg == "" {
			return "A chave da MEXC não tem permissão para enviar ordens. Ative a permissão de futuros na API."
		}
		return "A MEXC recusou a ordem: " + msg + ". Confira se a API tem permissão de futuros e envio de ordens."
	case code == 600 || strings.Contains(low, "signature"):
		return "Assinatura da MEXC inválida. Confira a API Key e a Secret Key."
	case msg != "":
		return fmt.Sprintf("MEXC recusou a operação (código %d): %s", code, msg)
	default:
		return fmt.Sprintf("MEXC recusou a operação (código %d).", code)
	}
}

func (c *MEXCClient) do(ctx context.Context, method, path string, params map[string]string, body []byte, signed bool) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	paramString := ""
	reqURL := c.base() + path
	var reader io.Reader
	switch method {
	case http.MethodGet, http.MethodDelete:
		paramString = mexcQueryString(params)
		if paramString != "" {
			reqURL += "?" + paramString
		}
	case http.MethodPost:
		if body == nil {
			body = []byte{}
		}
		paramString = string(body)
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if signed {
		if c.APIKey == "" || c.SecretKey == "" {
			return nil, fmt.Errorf("informe a API Key e a Secret Key da MEXC")
		}
		reqTime := strconv.FormatInt(time.Now().UnixMilli(), 10)
		req.Header.Set("ApiKey", c.APIKey)
		req.Header.Set("Request-Time", reqTime)
		req.Header.Set("Signature", c.Sign(method, reqTime, paramString))
		req.Header.Set("Recv-Window", MEXCRecvWindow)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("falha de rede com a MEXC: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("não foi possível ler a resposta da MEXC")
	}
	var env mexcEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("resposta inválida da MEXC (HTTP %d)", resp.StatusCode)
	}
	if !env.Success || (env.Code != 0 && env.Code != 200) {
		return nil, fmt.Errorf("%s", mexcHumanError(env.Code, env.Message))
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("MEXC respondeu HTTP %d", resp.StatusCode)
	}
	return env.Data, nil
}

func jsonFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	default:
		return 0
	}
}

func decodeObject(data json.RawMessage) (map[string]any, error) {
	if len(data) == 0 || string(data) == "null" {
		return nil, fmt.Errorf("resposta vazia da MEXC")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err == nil {
		return obj, nil
	}
	dec = json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var arr []map[string]any
	if err := dec.Decode(&arr); err != nil || len(arr) == 0 {
		return nil, fmt.Errorf("formato inesperado na resposta da MEXC")
	}
	return arr[0], nil
}

type mexcContract struct {
	Symbol       string
	ContractSize float64
	PriceUnit    float64
	MinVol       float64
	MaxLeverage  int
	APIAllowed   bool
}

func (c *MEXCClient) getContract(ctx context.Context, symbol string) (mexcContract, error) {
	data, err := c.do(ctx, http.MethodGet, "/api/v1/contract/detail", map[string]string{"symbol": symbol}, nil, false)
	if err != nil {
		return mexcContract{}, err
	}
	obj, err := decodeObject(data)
	if err != nil {
		return mexcContract{}, err
	}
	ct := mexcContract{
		Symbol:       symbol,
		ContractSize: jsonFloat(obj["contractSize"]),
		PriceUnit:    jsonFloat(obj["priceUnit"]),
		MinVol:       jsonFloat(obj["minVol"]),
		MaxLeverage:  int(jsonFloat(obj["maxLeverage"])),
		APIAllowed:   true,
	}
	if v, ok := obj["apiAllowed"]; ok {
		if b, ok := v.(bool); ok {
			ct.APIAllowed = b
		}
	}
	if ct.ContractSize <= 0 {
		ct.ContractSize = 0.001
	}
	if ct.PriceUnit <= 0 {
		ct.PriceUnit = 0.01
	}
	if ct.MinVol <= 0 {
		ct.MinVol = 1
	}
	if ct.MaxLeverage <= 0 {
		ct.MaxLeverage = 1000
	}
	return ct, nil
}

func (c *MEXCClient) GetTickerPrice(ctx context.Context, symbol string) (float64, error) {
	data, err := c.do(ctx, http.MethodGet, "/api/v1/contract/ticker", map[string]string{"symbol": symbol}, nil, false)
	if err != nil {
		return 0, err
	}
	obj, err := decodeObject(data)
	if err != nil {
		return 0, err
	}
	px := jsonFloat(obj["lastPrice"])
	if px <= 0 {
		px = jsonFloat(obj["fairPrice"])
	}
	if px <= 0 {
		return 0, fmt.Errorf("a MEXC não devolveu preço para %s", symbol)
	}
	return px, nil
}

func (c *MEXCClient) getUSDT(ctx context.Context) (available, equity float64, err error) {
	data, err := c.do(ctx, http.MethodGet, "/api/v1/private/account/asset/USDT", nil, nil, true)
	if err != nil {
		return 0, 0, err
	}
	obj, err := decodeObject(data)
	if err != nil {
		return 0, 0, err
	}
	return jsonFloat(obj["availableBalance"]), jsonFloat(obj["equity"]), nil
}

// TestConnection checks the gold contract and the signed USDT balance.
func (c *MEXCClient) TestConnection(ctx context.Context) (availableUSDT, equityUSDT, contractSize float64, maxLev int, err error) {
	ct, err := c.getContract(ctx, MEXCDefaultSymbol)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	if !ct.APIAllowed {
		return 0, 0, ct.ContractSize, ct.MaxLeverage, fmt.Errorf("a MEXC não permite ordens via API neste contrato")
	}
	availableUSDT, equityUSDT, err = c.getUSDT(ctx)
	if err != nil {
		return 0, 0, ct.ContractSize, ct.MaxLeverage, err
	}
	return availableUSDT, equityUSDT, ct.ContractSize, ct.MaxLeverage, nil
}

func (c *MEXCClient) GetOpenPositions(ctx context.Context, symbol string) ([]MEXCPosition, error) {
	params := map[string]string{}
	if symbol != "" {
		params["symbol"] = symbol
	}
	data, err := c.do(ctx, http.MethodGet, "/api/v1/private/position/open_positions", params, nil, true)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || string(data) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var rows []map[string]any
	if err := dec.Decode(&rows); err != nil {
		return nil, fmt.Errorf("não foi possível ler as posições abertas da MEXC")
	}
	out := make([]MEXCPosition, 0, len(rows))
	for _, row := range rows {
		hold := jsonFloat(row["holdVol"])
		if hold <= 0 {
			continue
		}
		out = append(out, MEXCPosition{
			PositionID:   int64(jsonFloat(row["positionId"])),
			Symbol:       fmt.Sprint(row["symbol"]),
			PositionType: int(jsonFloat(row["positionType"])),
			OpenType:     int(jsonFloat(row["openType"])),
			HoldVol:      hold,
			Leverage:     int(jsonFloat(row["leverage"])),
			HoldAvgPrice: jsonFloat(row["holdAvgPrice"]),
		})
	}
	return out, nil
}

func roundToUnit(price, unit float64) float64 {
	if unit <= 0 {
		unit = 0.01
	}
	return math.Round(price/unit) * unit
}

// mexcContractVol = floor((margin * leverage) / (price * contractSize)), at least 1 when one contract fits.
func mexcContractVol(marginUSDT, leverage, price, contractSize, available float64) (int, error) {
	if price <= 0 || contractSize <= 0 || leverage <= 0 {
		return 0, fmt.Errorf("preço ou contrato MEXC inválido")
	}
	oneMargin := (price * contractSize) / leverage
	if available+1e-9 < oneMargin {
		return 0, fmt.Errorf("saldo USDT insuficiente na MEXC: 1 contrato exige cerca de $%.4f de margem", oneMargin)
	}
	notional := marginUSDT * leverage
	vol := int(math.Floor(notional / (price * contractSize)))
	if vol < 1 {
		vol = 1
	}
	need := float64(vol) * oneMargin
	if available+1e-9 < need {
		maxVol := int(math.Floor(available / oneMargin))
		if maxVol < 1 {
			return 0, fmt.Errorf("saldo USDT insuficiente na MEXC para a margem desta ordem")
		}
		vol = maxVol
	}
	return vol, nil
}

func mexcStopPrices(price float64, side string, slPct, tpPct, leverage, priceUnit float64) (sl, tp float64) {
	slPct = clampForexSLPct(slPct, leverage)
	if tpPct <= 0 {
		tpPct = slPct * 2
	}
	if side == SideShort {
		sl = price * (1 + slPct/100)
		tp = price * (1 - tpPct/100)
	} else {
		sl = price * (1 - slPct/100)
		tp = price * (1 + tpPct/100)
	}
	return roundToUnit(sl, priceUnit), roundToUnit(tp, priceUnit)
}

func (c *MEXCClient) changeLeverage(ctx context.Context, symbol string, positionType, leverage int) error {
	body, err := json.Marshal(map[string]any{
		"positionType": positionType,
		"leverage":     leverage,
		"openType":     1,
		"symbol":       symbol,
	})
	if err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodPost, "/api/v1/private/position/change_leverage", nil, body, true)
	return err
}

func (c *MEXCClient) submitOrder(ctx context.Context, payload map[string]any) (string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	data, err := c.do(ctx, http.MethodPost, "/api/v1/private/order/submit", nil, body, true)
	if err != nil {
		return "", err
	}
	id := strings.Trim(string(data), `"`)
	if id == "" || id == "null" {
		return "", fmt.Errorf("a MEXC aceitou a ordem sem devolver o número")
	}
	return id, nil
}

// OpenMarketOrder opens an isolated market position on MEXC.
func (c *MEXCClient) OpenMarketOrder(ctx context.Context, symbol, side string, leverage int, marginUSDT, slPct, tpPct float64) (*MEXCOrderResult, error) {
	symbol = normalizeMEXCConfig(MEXCConfig{Symbol: symbol}).Symbol
	if side != SideShort {
		side = SideLong
	}
	if leverage < 1 {
		leverage = 1
	}
	price, err := c.GetTickerPrice(ctx, symbol)
	if err != nil {
		return nil, err
	}
	ct, err := c.getContract(ctx, symbol)
	if err != nil {
		return nil, err
	}
	if !ct.APIAllowed {
		return nil, fmt.Errorf("a MEXC não permite ordens via API em %s", symbol)
	}
	if leverage > ct.MaxLeverage {
		leverage = ct.MaxLeverage
	}
	available, _, err := c.getUSDT(ctx)
	if err != nil {
		return nil, err
	}
	if marginUSDT < 1 {
		marginUSDT = 1
	}
	vol, err := mexcContractVol(marginUSDT, float64(leverage), price, ct.ContractSize, available)
	if err != nil {
		return nil, err
	}
	sl, tp := mexcStopPrices(price, side, slPct, tpPct, float64(leverage), ct.PriceUnit)
	posType := 1
	orderSide := 1
	if side == SideShort {
		posType = 2
		orderSide = 3
	}
	if err := c.changeLeverage(ctx, symbol, posType, leverage); err != nil {
		return nil, err
	}
	orderID, err := c.submitOrder(ctx, map[string]any{
		"symbol":          symbol,
		"price":           roundToUnit(price, ct.PriceUnit),
		"vol":             vol,
		"side":            orderSide,
		"type":            5,
		"openType":        1,
		"leverage":        leverage,
		"stopLossPrice":   sl,
		"takeProfitPrice": tp,
	})
	if err != nil {
		return nil, err
	}
	return &MEXCOrderResult{
		OrderID:       orderID,
		Symbol:        symbol,
		Side:          side,
		Vol:           vol,
		Leverage:      leverage,
		Price:         price,
		MarginUSDT:    marginUSDT,
		StopLossPrice: sl,
		TakeProfit:    tp,
		OpenType:      1,
	}, nil
}

// CloseAllPositions market-closes every open contract on symbol.
func (c *MEXCClient) CloseAllPositions(ctx context.Context, symbol string) (int, error) {
	positions, err := c.GetOpenPositions(ctx, symbol)
	if err != nil {
		return 0, err
	}
	closed := 0
	for _, p := range positions {
		vol := int(math.Floor(p.HoldVol))
		if vol < 1 {
			continue
		}
		side := 4 // close long
		if p.PositionType == 2 {
			side = 2 // close short
		}
		openType := p.OpenType
		if openType == 0 {
			openType = 1
		}
		lev := p.Leverage
		if lev < 1 {
			lev = 1
		}
		_, err := c.submitOrder(ctx, map[string]any{
			"symbol":     p.Symbol,
			"price":      p.HoldAvgPrice,
			"vol":        vol,
			"side":       side,
			"type":       5,
			"openType":   openType,
			"leverage":   lev,
			"positionId": p.PositionID,
		})
		if err != nil {
			return closed, err
		}
		closed++
	}
	return closed, nil
}

func mexcDailyLossHit(dayStart, equity, maxLossPct float64) bool {
	if dayStart <= 0 || maxLossPct <= 0 {
		return false
	}
	dd := (dayStart - equity) / dayStart * 100
	return dd+1e-9 >= maxLossPct
}

func forexStopPcts(pos Position) (slPct, tpPct float64) {
	if pos.EntryPrice <= 0 {
		return 0, 0
	}
	if pos.NormalizedSide() == SideShort {
		if pos.StopLoss > 0 {
			slPct = (pos.StopLoss/pos.EntryPrice - 1) * 100
		}
		if pos.TakeProfit > 0 {
			tpPct = (1 - pos.TakeProfit/pos.EntryPrice) * 100
		}
		return slPct, tpPct
	}
	if pos.StopLoss > 0 {
		slPct = (1 - pos.StopLoss/pos.EntryPrice) * 100
	}
	if pos.TakeProfit > 0 {
		tpPct = (pos.TakeProfit/pos.EntryPrice - 1) * 100
	}
	return slPct, tpPct
}

func mexcDayKey(now time.Time) string {
	return now.UTC().Format("2006-01-02")
}

func (e *Engine) mexcStatusLocked() MEXCStatus {
	cfg := normalizeMEXCConfig(e.mexcCfg)
	logs := e.mexcLogs
	if logs == nil {
		logs = []MEXCLogEntry{}
	}
	if len(logs) > 5 {
		logs = logs[len(logs)-5:]
	}
	cp := make([]MEXCLogEntry, len(logs))
	copy(cp, logs)
	return MEXCStatus{
		Configured:    cfg.APIKey != "" && cfg.SecretKey != "",
		LiveEnabled:   cfg.LiveEnabled,
		Symbol:        cfg.Symbol,
		Connected:     e.mexcConnected,
		AvailableUSDT: e.mexcAvailable,
		EquityUSDT:    e.mexcEquity,
		OpenPositions: e.mexcOpenCount,
		LastError:     e.mexcLastError,
		LastSyncAt:    e.mexcLastSyncAt,
		HasSecret:     cfg.SecretKey != "",
		APIKeyTail:    maskAPIKeyTail(cfg.APIKey),
		MarginPct:     cfg.MarginPct,
		MaxDailyLoss:  cfg.MaxDailyLossPct,
		Logs:          cp,
	}
}

func (e *Engine) MEXCStatus() MEXCStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.mexcStatusLocked()
}

func (e *Engine) pushMEXCLogLocked(level, msg string) {
	e.mexcLogs = append(e.mexcLogs, MEXCLogEntry{TS: nowUnix(), Level: level, Message: msg})
	if len(e.mexcLogs) > mexcLogCap {
		e.mexcLogs = e.mexcLogs[len(e.mexcLogs)-mexcLogCap:]
	}
	tone := "blue"
	if level == "error" {
		tone = "red"
		e.mexcLastError = msg
	} else if level == "ok" {
		tone = "green"
		e.mexcLastError = ""
	}
	e.pushFeedLocked("MEXC", "XAUUSD", msg, strings.ToUpper(level), tone)
}

func (e *Engine) clientSnapshotLocked() *MEXCClient {
	base := MEXCDefaultBaseURL
	var hc *http.Client
	if e.mexcClient != nil {
		base = e.mexcClient.BaseURL
		hc = e.mexcClient.HTTPClient
	}
	return &MEXCClient{
		BaseURL:    base,
		HTTPClient: hc,
		APIKey:     e.mexcCfg.APIKey,
		SecretKey:  e.mexcCfg.SecretKey,
	}
}

// SaveMEXCConfig keeps the stored secret when the incoming secret is empty.
func (e *Engine) SaveMEXCConfig(in MEXCConfig) MEXCStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := e.mexcCfg
	if strings.TrimSpace(in.APIKey) != "" {
		next.APIKey = strings.TrimSpace(in.APIKey)
	}
	if strings.TrimSpace(in.SecretKey) != "" {
		next.SecretKey = strings.TrimSpace(in.SecretKey)
	}
	if strings.TrimSpace(in.Symbol) != "" {
		next.Symbol = in.Symbol
	}
	next.LiveEnabled = in.LiveEnabled
	if in.MarginPct > 0 {
		next.MarginPct = in.MarginPct
	}
	if in.MaxDailyLossPct > 0 {
		next.MaxDailyLossPct = in.MaxDailyLossPct
	}
	e.mexcCfg = normalizeMEXCConfig(next)
	if e.mexcCfg.LiveEnabled && e.mexcCfg.APIKey != "" && e.mexcCfg.SecretKey != "" {
		e.tradeMode = TradeModeReal
	} else if !e.mexcCfg.LiveEnabled {
		e.tradeMode = TradeModePaper
	}
	if e.mexcClient == nil {
		e.mexcClient = NewMEXCClient(e.mexcCfg.APIKey, e.mexcCfg.SecretKey)
	} else {
		e.mexcClient.APIKey = e.mexcCfg.APIKey
		e.mexcClient.SecretKey = e.mexcCfg.SecretKey
	}
	mode := "PAPER"
	if e.mexcCfg.LiveEnabled {
		mode = "AO VIVO"
	}
	e.pushMEXCLogLocked("ok", fmt.Sprintf("Configuração MEXC salva · %s · %s · margem %.0f%%", e.mexcCfg.Symbol, mode, e.mexcCfg.MarginPct))
	e.saveStateLocked()
	return e.mexcStatusLocked()
}

func (e *Engine) TestMEXC(ctx context.Context) (MEXCStatus, error) {
	e.mu.Lock()
	client := e.clientSnapshotLocked()
	symbol := normalizeMEXCConfig(e.mexcCfg).Symbol
	e.mu.Unlock()

	avail, equity, size, maxLev, err := client.TestConnection(ctx)
	if err == nil && symbol != MEXCDefaultSymbol {
		if ct, cErr := client.getContract(ctx, symbol); cErr != nil {
			err = cErr
		} else {
			size = ct.ContractSize
			maxLev = ct.MaxLeverage
		}
	}
	var positions []MEXCPosition
	if err == nil {
		positions, err = client.GetOpenPositions(ctx, symbol)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.mexcLastSyncAt = nowUnix()
	if err != nil {
		e.mexcConnected = false
		e.pushMEXCLogLocked("error", err.Error())
		e.saveStateLocked()
		return e.mexcStatusLocked(), err
	}
	e.mexcConnected = true
	e.mexcAvailable = avail
	e.mexcEquity = equity
	e.mexcOpenCount = len(positions)
	e.noteMEXCDayLocked(equity)
	e.pushMEXCLogLocked("ok", fmt.Sprintf("Conexão MEXC ok · saldo $%.2f USDT · contrato %.4f · até %dx", avail, size, maxLev))
	e.saveStateLocked()
	return e.mexcStatusLocked(), nil
}

func (e *Engine) noteMEXCDayLocked(equity float64) {
	day := mexcDayKey(time.Now())
	if e.mexcDayKey != day || e.mexcDayStartEquity <= 0 {
		e.mexcDayKey = day
		e.mexcDayStartEquity = equity
	}
}

func (e *Engine) CloseMEXC(ctx context.Context) (int, error) {
	e.mu.Lock()
	client := e.clientSnapshotLocked()
	symbol := normalizeMEXCConfig(e.mexcCfg).Symbol
	configured := e.mexcCfg.APIKey != "" && e.mexcCfg.SecretKey != ""
	e.mu.Unlock()
	if !configured {
		return 0, fmt.Errorf("salve a API Key e a Secret Key da MEXC antes de fechar")
	}
	n, err := client.CloseAllPositions(ctx, symbol)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mexcLastSyncAt = nowUnix()
	if err != nil {
		e.pushMEXCLogLocked("error", "Falha ao fechar posição MEXC: "+err.Error())
		e.saveStateLocked()
		return n, err
	}
	e.mexcOpenCount = 0
	e.pushMEXCLogLocked("ok", fmt.Sprintf("Posições MEXC fechadas: %d", n))
	e.saveStateLocked()
	return n, nil
}

func (e *Engine) mirrorMEXCOpen(pos Position) {
	e.mu.RLock()
	cfg := normalizeMEXCConfig(e.mexcCfg)
	live := cfg.LiveEnabled && cfg.APIKey != "" && cfg.SecretKey != ""
	client := e.clientSnapshotLocked()
	dayKey := e.mexcDayKey
	dayStart := e.mexcDayStartEquity
	e.mu.RUnlock()
	if !live || client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		avail, equity, err := client.getUSDT(ctx)
		if err != nil {
			e.finishMEXCMirror(false, 0, 0, 0, "Abertura MEXC bloqueada: "+err.Error())
			return
		}
		e.mu.Lock()
		e.noteMEXCDayLocked(equity)
		start := e.mexcDayStartEquity
		if dayKey != "" && dayKey == e.mexcDayKey && dayStart > 0 {
			start = e.mexcDayStartEquity
		}
		blocked := mexcDailyLossHit(start, equity, cfg.MaxDailyLossPct)
		e.mexcAvailable = avail
		e.mexcEquity = equity
		e.mu.Unlock()
		if blocked {
			e.finishMEXCMirror(false, avail, equity, -1, fmt.Sprintf("Trava de perda diária MEXC: queda de %.2f%% atingiu o limite de %.2f%%. Nova ordem ao vivo bloqueada.", (start-equity)/start*100, cfg.MaxDailyLossPct))
			return
		}
		margin := avail * cfg.MarginPct / 100
		if margin < 1 {
			margin = 1
		}
		lev := int(math.Round(pos.Leverage))
		if lev < 1 {
			lev = 1
		}
		slPct, tpPct := forexStopPcts(pos)
		res, err := client.OpenMarketOrder(ctx, cfg.Symbol, pos.NormalizedSide(), lev, margin, slPct, tpPct)
		if err != nil {
			e.finishMEXCMirror(false, avail, equity, -1, "Falha ao abrir na MEXC: "+err.Error())
			return
		}
		e.finishMEXCMirror(true, avail, equity, 1, fmt.Sprintf("MEXC %s %s · %d contratos · %dx · SL %.2f · TP %.2f · ordem %s", res.Side, res.Symbol, res.Vol, res.Leverage, res.StopLossPrice, res.TakeProfit, res.OrderID))
	}()
}

func (e *Engine) mirrorMEXCClose() {
	e.mu.RLock()
	cfg := normalizeMEXCConfig(e.mexcCfg)
	live := cfg.LiveEnabled && cfg.APIKey != "" && cfg.SecretKey != ""
	client := e.clientSnapshotLocked()
	e.mu.RUnlock()
	if !live || client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		n, err := client.CloseAllPositions(ctx, cfg.Symbol)
		if err != nil {
			e.finishMEXCMirror(false, 0, 0, -1, "Falha ao fechar na MEXC: "+err.Error())
			return
		}
		e.finishMEXCMirror(true, 0, 0, 0, fmt.Sprintf("MEXC fechou %d posição(ões) em %s", n, cfg.Symbol))
	}()
}

func (e *Engine) finishMEXCMirror(ok bool, avail, equity float64, openDelta int, msg string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mexcLastSyncAt = nowUnix()
	if avail > 0 {
		e.mexcAvailable = avail
	}
	if equity > 0 {
		e.mexcEquity = equity
		e.mexcConnected = true
		if e.realModeLocked() {
			e.noteRealEquityLocked(equity)
		}
	}
	if openDelta >= 0 {
		e.mexcOpenCount = openDelta
	}
	level := "ok"
	if !ok {
		level = "error"
	}
	e.pushMEXCLogLocked(level, msg)
	e.saveStateLocked()
}

func registerMEXCRoutes(mux *http.ServeMux, desk *Desk) {
	mux.HandleFunc("/api/mexc/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusOK, desk.real.MEXCStatus())
	})
	mux.HandleFunc("/api/mexc/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			APIKey          string   `json:"api_key"`
			SecretKey       string   `json:"secret_key"`
			Symbol          string   `json:"symbol"`
			LiveEnabled     *bool    `json:"live_enabled"`
			MarginPct       *float64 `json:"margin_pct"`
			MaxDailyLossPct *float64 `json:"max_daily_loss_pct"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido: " + err.Error()})
			return
		}
		cfg := MEXCConfig{APIKey: body.APIKey, SecretKey: body.SecretKey, Symbol: body.Symbol}
		if body.LiveEnabled != nil {
			cfg.LiveEnabled = *body.LiveEnabled
		} else {
			cfg.LiveEnabled = desk.real.MEXCStatus().LiveEnabled
		}
		if body.MarginPct != nil {
			cfg.MarginPct = *body.MarginPct
		}
		if body.MaxDailyLossPct != nil {
			cfg.MaxDailyLossPct = *body.MaxDailyLossPct
		}
		writeJSON(w, http.StatusOK, desk.SaveMEXCConfig(cfg))
	})
	mux.HandleFunc("/api/mexc/test", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		st, err := desk.real.TestMEXC(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "mexc": st})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("/api/mexc/close", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		n, err := desk.real.CloseMEXC(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "closed": n, "mexc": desk.real.MEXCStatus()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"closed": n, "mexc": desk.real.MEXCStatus()})
	})
}
