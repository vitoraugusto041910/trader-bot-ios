package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

// capital feed cache lives on MarketClient; these TTLs stay inside Capital.com rate limits.
const (
	capitalQuoteTTL  = 4 * time.Second
	capitalCandleTTL = 25 * time.Second
)

const (
	CapitalDemoBaseURL   = "https://demo-api-capital.backend-capital.com"
	CapitalLiveBaseURL   = "https://api-capital.backend-capital.com"
	CapitalDefaultEpic   = "GOLD"
	CapitalDefaultMargin = 5.0
	capitalLogCap        = 20
	capitalSessionTTL    = 8 * time.Minute
)

type CapitalConfig struct {
	APIKey      string  `json:"api_key"`
	Identifier  string  `json:"identifier"`
	Password    string  `json:"password"`
	Epic        string  `json:"epic"`
	Demo        bool    `json:"demo"`
	LiveEnabled bool    `json:"live_enabled"`
	MarginPct   float64 `json:"margin_pct"`
}

type CapitalStatus struct {
	Configured    bool           `json:"configured"`
	LiveEnabled   bool           `json:"live_enabled"`
	Demo          bool           `json:"demo"`
	Epic          string         `json:"epic"`
	Connected     bool           `json:"connected"`
	Available     float64        `json:"available"`
	Balance       float64        `json:"balance"`
	Equity        float64        `json:"equity"`
	Currency      string         `json:"currency,omitempty"`
	MinDealSize   float64        `json:"min_deal_size,omitempty"`
	SizeStep      float64        `json:"size_step,omitempty"`
	Leverage      float64        `json:"leverage,omitempty"`
	Bid           float64        `json:"bid,omitempty"`
	Offer         float64        `json:"offer,omitempty"`
	MarketStatus  string         `json:"market_status,omitempty"`
	OpenPositions int            `json:"open_positions"`
	LastError     string         `json:"last_error,omitempty"`
	LastSyncAt    int64          `json:"last_sync_at,omitempty"`
	HasAPIKey     bool           `json:"has_api_key"`
	HasPassword   bool           `json:"has_password"`
	APIKeyTail    string         `json:"api_key_tail,omitempty"`
	Identifier    string         `json:"identifier,omitempty"`
	MarginPct     float64        `json:"margin_pct"`
	Logs          []MEXCLogEntry `json:"logs"`
}

type CapitalMarket struct {
	Epic         string
	MinDealSize  float64
	SizeStep     float64
	MarginFactor float64
	Leverage     float64
	Bid          float64
	Offer        float64
	MarketStatus string
}

type CapitalAccount struct {
	AccountID string
	Currency  string
	Available float64
	Balance   float64
	Equity    float64
	Preferred bool
}

type CapitalClient struct {
	BaseURL    string
	HTTPClient *http.Client
	APIKey     string
	Identifier string
	Password   string

	mu        sync.Mutex
	cst       string
	security  string
	sessionAt time.Time
}

func normalizeCapitalConfig(in CapitalConfig) CapitalConfig {
	in.APIKey = strings.TrimSpace(in.APIKey)
	in.Identifier = strings.TrimSpace(in.Identifier)
	in.Password = strings.TrimSpace(in.Password)
	in.Epic = strings.ToUpper(strings.TrimSpace(in.Epic))
	if in.Epic == "" {
		in.Epic = CapitalDefaultEpic
	}
	if in.MarginPct <= 0 {
		in.MarginPct = CapitalDefaultMargin
	}
	if in.MarginPct > 100 {
		in.MarginPct = 100
	}
	return in
}

func (c CapitalConfig) configured() bool {
	return c.APIKey != "" && c.Identifier != "" && c.Password != ""
}

func capitalBaseURL(demo bool) string {
	if demo {
		return CapitalDemoBaseURL
	}
	return CapitalLiveBaseURL
}

func NewCapitalClient(cfg CapitalConfig) *CapitalClient {
	cfg = normalizeCapitalConfig(cfg)
	return &CapitalClient{
		BaseURL:    capitalBaseURL(cfg.Demo),
		HTTPClient: &http.Client{Timeout: 12 * time.Second},
		APIKey:     cfg.APIKey,
		Identifier: cfg.Identifier,
		Password:   cfg.Password,
	}
}

func (c *CapitalClient) http() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 12 * time.Second}
}

func (c *CapitalClient) login(ctx context.Context) error {
	body, _ := json.Marshal(map[string]any{
		"identifier":        c.Identifier,
		"password":          c.Password,
		"encryptedPassword": false,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/api/v1/session", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-CAP-API-KEY", c.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("Capital.com sem resposta: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("login Capital.com HTTP %d: %s", resp.StatusCode, capitalAPIError(raw))
	}
	cst := resp.Header.Get("CST")
	sec := resp.Header.Get("X-SECURITY-TOKEN")
	if cst == "" || sec == "" {
		return fmt.Errorf("login Capital.com sem CST/X-SECURITY-TOKEN")
	}
	c.mu.Lock()
	c.cst = cst
	c.security = sec
	c.sessionAt = time.Now()
	c.mu.Unlock()
	return nil
}

func (c *CapitalClient) ensureSession(ctx context.Context, force bool) error {
	c.mu.Lock()
	fresh := c.cst != "" && c.security != "" && time.Since(c.sessionAt) < capitalSessionTTL
	c.mu.Unlock()
	if fresh && !force {
		return nil
	}
	return c.login(ctx)
}

func (c *CapitalClient) do(ctx context.Context, method, path string, payload any) ([]byte, int, error) {
	if err := c.ensureSession(ctx, false); err != nil {
		return nil, 0, err
	}
	raw, code, err := c.doOnce(ctx, method, path, payload)
	if err != nil {
		return nil, code, err
	}
	if code == http.StatusUnauthorized {
		if err := c.ensureSession(ctx, true); err != nil {
			return nil, code, err
		}
		return c.doOnce(ctx, method, path, payload)
	}
	return raw, code, nil
}

func (c *CapitalClient) doOnce(ctx context.Context, method, path string, payload any) ([]byte, int, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, body)
	if err != nil {
		return nil, 0, err
	}
	c.mu.Lock()
	req.Header.Set("CST", c.cst)
	req.Header.Set("X-SECURITY-TOKEN", c.security)
	c.mu.Unlock()
	req.Header.Set("X-CAP-API-KEY", c.APIKey)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("Capital.com sem resposta: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return raw, resp.StatusCode, nil
}

func capitalAPIError(raw []byte) string {
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		if code, ok := obj["errorCode"].(string); ok && code != "" {
			return code
		}
		if msg, ok := obj["message"].(string); ok && msg != "" {
			return msg
		}
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "erro sem detalhe"
	}
	if len(text) > 240 {
		return text[:240]
	}
	return text
}

func capitalNum(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		var f float64
		fmt.Sscanf(n, "%f", &f)
		return f
	default:
		return 0
	}
}

func (c *CapitalClient) Accounts(ctx context.Context) (CapitalAccount, error) {
	raw, code, err := c.do(ctx, http.MethodGet, "/api/v1/accounts", nil)
	if err != nil {
		return CapitalAccount{}, err
	}
	if code < 200 || code >= 300 {
		return CapitalAccount{}, fmt.Errorf("contas Capital.com HTTP %d: %s", code, capitalAPIError(raw))
	}
	var resp struct {
		Accounts []struct {
			AccountID string `json:"accountId"`
			Preferred bool   `json:"preferred"`
			Currency  string `json:"currency"`
			Balance   struct {
				Balance    float64 `json:"balance"`
				Deposit    float64 `json:"deposit"`
				Available  float64 `json:"available"`
				ProfitLoss float64 `json:"profitLoss"`
			} `json:"balance"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return CapitalAccount{}, fmt.Errorf("resposta de contas Capital.com inválida")
	}
	if len(resp.Accounts) == 0 {
		return CapitalAccount{}, fmt.Errorf("Capital.com não retornou conta")
	}
	pick := resp.Accounts[0]
	for _, acc := range resp.Accounts {
		if acc.Preferred || strings.EqualFold(acc.Currency, "USD") {
			pick = acc
			if acc.Preferred {
				break
			}
		}
	}
	equity := capitalEquity(pick.Balance.Balance, pick.Balance.Deposit, pick.Balance.ProfitLoss)
	avail := pick.Balance.Available
	if avail <= 0 {
		avail = pick.Balance.Balance
	}
	return CapitalAccount{
		AccountID: pick.AccountID,
		Currency:  pick.Currency,
		Available: avail,
		Balance:   pick.Balance.Balance,
		Equity:    equity,
		Preferred: pick.Preferred,
	}, nil
}

func nestedNum(obj map[string]any, keys ...string) float64 {
	var cur any = obj
	for _, key := range keys {
		m, ok := cur.(map[string]any)
		if !ok {
			return 0
		}
		cur = m[key]
	}
	return capitalNum(cur)
}

func (c *CapitalClient) SearchMarkets(ctx context.Context, term string) ([]CapitalMarket, error) {
	raw, code, err := c.do(ctx, http.MethodGet, "/api/v1/markets?searchTerm="+term, nil)
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("busca Capital.com HTTP %d", code)
	}
	var obj struct {
		Markets []map[string]any `json:"markets"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return nil, fmt.Errorf("busca Capital.com inválida")
	}
	out := make([]CapitalMarket, 0, len(obj.Markets))
	for _, m := range obj.Markets {
		epic, _ := m["epic"].(string)
		if epic == "" {
			continue
		}
		status, _ := m["marketStatus"].(string)
		out = append(out, CapitalMarket{Epic: epic, Bid: capitalNum(m["bid"]), Offer: capitalNum(m["offer"]), MarketStatus: status})
	}
	return out, nil
}

func (c *CapitalClient) Market(ctx context.Context, epic string) (CapitalMarket, error) {
	if epic == "" {
		epic = CapitalDefaultEpic
	}
	raw, code, err := c.do(ctx, http.MethodGet, "/api/v1/markets/"+epic, nil)
	if err != nil {
		return CapitalMarket{}, err
	}
	if code < 200 || code >= 300 {
		return CapitalMarket{}, fmt.Errorf("mercado %s HTTP %d: %s", epic, code, capitalAPIError(raw))
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return CapitalMarket{}, fmt.Errorf("mercado %s inválido", epic)
	}
	minDeal := nestedNum(obj, "dealingRules", "minDealSize", "value")
	step := nestedNum(obj, "dealingRules", "minSizeIncrement", "value")
	if step <= 0 {
		step = nestedNum(obj, "dealingRules", "minStepDistance", "value")
	}
	if step <= 0 {
		step = minDeal
	}
	margin := nestedNum(obj, "instrument", "marginFactor")
	lev := 1.0
	if margin > 0 && margin <= 1 {
		lev = 1 / margin
	} else if margin > 1 {
		lev = 100 / margin
	}
	return CapitalMarket{
		Epic:         epic,
		MinDealSize:  minDeal,
		SizeStep:     step,
		MarginFactor: margin,
		Leverage:     lev,
		Bid:          nestedNum(obj, "snapshot", "bid"),
		Offer:        nestedNum(obj, "snapshot", "offer"),
		MarketStatus: fmt.Sprint(nestedGet(obj, "snapshot", "marketStatus")),
	}, nil
}

func nestedGet(obj map[string]any, keys ...string) any {
	var cur any = obj
	for _, key := range keys {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[key]
	}
	if cur == nil {
		return ""
	}
	return cur
}

func roundCapitalSize(size, minDeal, step float64) float64 {
	if step <= 0 {
		step = minDeal
	}
	if step <= 0 {
		step = 0.01
	}
	if size < minDeal {
		size = minDeal
	}
	steps := math.Floor((size/step)+1e-9) * step
	if steps < minDeal {
		steps = minDeal
	}
	return math.Round(steps*1e6) / 1e6
}

func capitalOrderSize(balance, marginPct, leverage, price, minDeal, step float64) float64 {
	if price <= 0 {
		return minDeal
	}
	if leverage <= 0 {
		leverage = 1
	}
	if marginPct <= 0 {
		marginPct = CapitalDefaultMargin
	}
	notional := balance * marginPct / 100 * leverage
	return roundCapitalSize(notional/price, minDeal, step)
}

func (c *CapitalClient) OpenPosition(ctx context.Context, epic, side string, size, stop, profit float64) (string, error) {
	dir := "BUY"
	if side == SideShort || strings.EqualFold(side, "SELL") {
		dir = "SELL"
	}
	payload := map[string]any{"epic": epic, "direction": dir, "size": size}
	if stop > 0 {
		payload["stopLevel"] = stop
	}
	if profit > 0 {
		payload["profitLevel"] = profit
	}
	raw, code, err := c.do(ctx, http.MethodPost, "/api/v1/positions", payload)
	if err != nil {
		return "", err
	}
	if code < 200 || code >= 300 {
		return "", fmt.Errorf("abertura Capital.com HTTP %d: %s", code, capitalAPIError(raw))
	}
	var resp struct {
		DealReference string `json:"dealReference"`
	}
	_ = json.Unmarshal(raw, &resp)
	if resp.DealReference == "" {
		return "", fmt.Errorf("Capital.com não devolveu dealReference: %s", capitalAPIError(raw))
	}
	return resp.DealReference, nil
}

type CapitalConfirm struct {
	DealID string
	Level  float64
}

func (c *CapitalClient) Confirm(ctx context.Context, dealRef string) (CapitalConfirm, error) {
	raw, code, err := c.do(ctx, http.MethodGet, "/api/v1/confirms/"+dealRef, nil)
	if err != nil {
		return CapitalConfirm{}, err
	}
	if code < 200 || code >= 300 {
		return CapitalConfirm{}, fmt.Errorf("confirmação Capital.com HTTP %d: %s", code, capitalAPIError(raw))
	}
	var resp struct {
		DealStatus string  `json:"dealStatus"`
		DealID     string  `json:"dealId"`
		Reason     string  `json:"reason"`
		ErrorCode  string  `json:"errorCode"`
		Status     string  `json:"status"`
		Level      float64 `json:"level"`
	}
	_ = json.Unmarshal(raw, &resp)
	status := resp.DealStatus
	if status == "" {
		status = resp.Status
	}
	if strings.EqualFold(status, "REJECTED") || strings.EqualFold(status, "DECLINED") {
		reason := resp.Reason
		if reason == "" {
			reason = resp.ErrorCode
		}
		if reason == "" {
			reason = capitalAPIError(raw)
		}
		return CapitalConfirm{}, fmt.Errorf("Capital.com recusou a ordem: %s", reason)
	}
	return CapitalConfirm{DealID: resp.DealID, Level: resp.Level}, nil
}

// capitalEquity returns Capital.com equity without counting open P&L twice.
// GET /accounts reports balance.balance as equity when it already equals deposit+profitLoss.
// If balance is only Funds, equity is Funds + profitLoss.
func capitalEquity(balance, deposit, profitLoss float64) float64 {
	if deposit > 0 {
		equityFromFunds := deposit + profitLoss
		if math.Abs(balance-equityFromFunds) <= 0.02 {
			return balance
		}
		if math.Abs(balance-deposit) <= 0.02 {
			return balance + profitLoss
		}
		return equityFromFunds
	}
	if balance > 0 {
		return balance
	}
	return balance + profitLoss
}

func capitalMid(bid, ask float64) float64 {
	if bid > 0 && ask > 0 {
		return (bid + ask) / 2
	}
	if bid > 0 {
		return bid
	}
	return ask
}

func capitalResolution(tf string) string {
	switch tf {
	case "5m":
		return "MINUTE_5"
	case "15m":
		return "MINUTE_15"
	case "1h":
		return "HOUR"
	default:
		return "MINUTE_15"
	}
}

func (c *CapitalClient) Candles(ctx context.Context, epic, tf string, limit int) ([]Candle, error) {
	if epic == "" {
		epic = CapitalDefaultEpic
	}
	if limit <= 0 {
		limit = 72
	}
	path := fmt.Sprintf("/api/v1/prices/%s?resolution=%s&max=%d", epic, capitalResolution(tf), limit)
	raw, code, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("velas Capital.com HTTP %d: %s", code, capitalAPIError(raw))
	}
	var resp struct {
		Prices []struct {
			SnapshotTimeUTC string `json:"snapshotTimeUTC"`
			SnapshotTime    string `json:"snapshotTime"`
			OpenPrice       struct {
				Bid float64 `json:"bid"`
				Ask float64 `json:"ask"`
			} `json:"openPrice"`
			ClosePrice struct {
				Bid float64 `json:"bid"`
				Ask float64 `json:"ask"`
			} `json:"closePrice"`
			HighPrice struct {
				Bid float64 `json:"bid"`
				Ask float64 `json:"ask"`
			} `json:"highPrice"`
			LowPrice struct {
				Bid float64 `json:"bid"`
				Ask float64 `json:"ask"`
			} `json:"lowPrice"`
			LastTradedVolume float64 `json:"lastTradedVolume"`
		} `json:"prices"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("velas Capital.com inválidas")
	}
	out := make([]Candle, 0, len(resp.Prices))
	for _, p := range resp.Prices {
		stamp := p.SnapshotTimeUTC
		if stamp == "" {
			stamp = p.SnapshotTime
		}
		ts, err := time.Parse("2006-01-02T15:04:05", stamp)
		if err != nil {
			ts, err = time.Parse(time.RFC3339, stamp)
		}
		if err != nil {
			continue
		}
		out = append(out, Candle{
			TS:     ts.Unix(),
			Open:   capitalMid(p.OpenPrice.Bid, p.OpenPrice.Ask),
			High:   capitalMid(p.HighPrice.Bid, p.HighPrice.Ask),
			Low:    capitalMid(p.LowPrice.Bid, p.LowPrice.Ask),
			Close:  capitalMid(p.ClosePrice.Bid, p.ClosePrice.Ask),
			Volume: p.LastTradedVolume,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("Capital.com não devolveu velas de %s", epic)
	}
	return out, nil
}

func (c *CapitalClient) UpdatePositionStops(ctx context.Context, dealID string, stop, profit float64) error {
	if dealID == "" {
		return fmt.Errorf("dealId vazio")
	}
	payload := map[string]any{}
	if stop > 0 {
		payload["stopLevel"] = stop
	}
	if profit > 0 {
		payload["profitLevel"] = profit
	}
	if len(payload) == 0 {
		return nil
	}
	raw, code, err := c.do(ctx, http.MethodPut, "/api/v1/positions/"+dealID, payload)
	if err != nil {
		return err
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("atualização SL/TP Capital.com HTTP %d: %s", code, capitalAPIError(raw))
	}
	return nil
}

func (c *CapitalClient) CloseEpic(ctx context.Context, epic string) (int, error) {
	raw, code, err := c.do(ctx, http.MethodGet, "/api/v1/positions", nil)
	if err != nil {
		return 0, err
	}
	if code < 200 || code >= 300 {
		return 0, fmt.Errorf("posições Capital.com HTTP %d: %s", code, capitalAPIError(raw))
	}
	var resp struct {
		Positions []struct {
			Position struct {
				DealID string `json:"dealId"`
			} `json:"position"`
			Market struct {
				Epic string `json:"epic"`
			} `json:"market"`
		} `json:"positions"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return 0, fmt.Errorf("lista de posições Capital.com inválida")
	}
	closed := 0
	for _, item := range resp.Positions {
		if epic != "" && item.Market.Epic != "" && !strings.EqualFold(item.Market.Epic, epic) {
			continue
		}
		if item.Position.DealID == "" {
			continue
		}
		delRaw, delCode, delErr := c.do(ctx, http.MethodDelete, "/api/v1/positions/"+item.Position.DealID, nil)
		if delErr != nil {
			return closed, delErr
		}
		if delCode < 200 || delCode >= 300 {
			return closed, fmt.Errorf("fechamento Capital.com HTTP %d: %s", delCode, capitalAPIError(delRaw))
		}
		closed++
	}
	return closed, nil
}
