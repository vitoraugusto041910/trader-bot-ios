package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	NewsCalendarURL   = "https://nfs.faireconomy.media/ff_calendar_thisweek.json"
	NewsModeHunter    = "hunter"
	NewsModeShield    = "shield"
	NewsModeOff       = "off"
	newsCacheTTL      = 30 * time.Minute
	newsShieldWindow  = 15 * time.Minute
	newsHunterArm     = 2 * time.Minute
	newsHunterFireFor = 10 * time.Minute
	newsBreakoutPct   = 0.20
)

type NewsEvent struct {
	Title   string `json:"title"`
	Country string `json:"country"`
	Impact  string `json:"impact"`
	Date    string `json:"date"`
	Unix    int64  `json:"unix"`
}

type NewsStatus struct {
	Mode       string      `json:"mode"`
	Badge      string      `json:"badge"`
	NextTitle  string      `json:"next_title,omitempty"`
	NextUnix   int64       `json:"next_unix,omitempty"`
	Events     []NewsEvent `json:"events"`
	UpdatedAt  int64       `json:"updated_at,omitempty"`
	LastError  string      `json:"last_error,omitempty"`
	Crypto     []CryptoNewsItem `json:"crypto,omitempty"`
	MarketRisk string           `json:"market_risk,omitempty"`
	CryptoAt   int64            `json:"crypto_updated_at,omitempty"`
	CryptoErr  string           `json:"crypto_error,omitempty"`
}

type newsCache struct {
	mu        sync.Mutex
	url       string
	client    *http.Client
	fetchedAt time.Time
	events    []NewsEvent
	lastErr   string
}

func normalizeNewsMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case NewsModeHunter, "cacador", "caçador":
		return NewsModeHunter
	case NewsModeOff, "desligado":
		return NewsModeOff
	default:
		return NewsModeShield
	}
}

func parseNewsTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("data vazia")
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), nil
	}
	if ts, err := time.Parse("2006-01-02T15:04:05-0700", raw); err == nil {
		return ts.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("data inválida: %s", raw)
}

func filterHighImpactUSD(raw []NewsEvent) []NewsEvent {
	out := make([]NewsEvent, 0, len(raw))
	for _, ev := range raw {
		if !strings.EqualFold(strings.TrimSpace(ev.Country), "USD") {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(ev.Impact), "High") {
			continue
		}
		ts, err := parseNewsTime(ev.Date)
		if err != nil {
			continue
		}
		ev.Unix = ts.Unix()
		ev.Country = "USD"
		ev.Impact = "High"
		out = append(out, ev)
	}
	return out
}

func (c *newsCache) refresh(force bool) []NewsEvent {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ttl := newsCacheTTL
	if c.lastErr != "" {
		ttl = 2 * time.Minute
	}
	if !force && !c.fetchedAt.IsZero() && time.Since(c.fetchedAt) < ttl {
		return append([]NewsEvent(nil), c.events...)
	}
	url := c.url
	if url == "" {
		url = NewsCalendarURL
	}
	client := c.client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		c.lastErr = err.Error()
		return append([]NewsEvent(nil), c.events...)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "SolanaTraderDesktop/4.0")
	resp, err := client.Do(req)
	if err != nil {
		c.lastErr = err.Error()
		c.fetchedAt = time.Now()
		return append([]NewsEvent(nil), c.events...)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		c.lastErr = fmt.Sprintf("calendário HTTP %d", resp.StatusCode)
		c.fetchedAt = time.Now()
		return append([]NewsEvent(nil), c.events...)
	}
	var raw []NewsEvent
	if err := json.Unmarshal(body, &raw); err != nil {
		c.lastErr = "calendário inválido"
		c.fetchedAt = time.Now()
		return append([]NewsEvent(nil), c.events...)
	}
	c.events = filterHighImpactUSD(raw)
	c.fetchedAt = time.Now()
	c.lastErr = ""
	return append([]NewsEvent(nil), c.events...)
}

func newsEventKey(ev NewsEvent) string {
	return fmt.Sprintf("%d:%s", ev.Unix, ev.Title)
}

func (e *Engine) newsClient() *newsCache {
	if e.news == nil {
		e.news = &newsCache{url: NewsCalendarURL, client: &http.Client{Timeout: 8 * time.Second}}
	}
	return e.news
}

func (e *Engine) refreshNewsCalendar() {
	events := e.newsClient().refresh(false)
	e.mu.Lock()
	e.newsEvents = events
	e.mu.Unlock()
	e.kickCryptoNews()
}

func upcomingNews(events []NewsEvent, now time.Time) []NewsEvent {
	out := make([]NewsEvent, 0, 5)
	cutoff := now.Add(-newsHunterFireFor).Unix()
	for _, ev := range events {
		if ev.Unix >= cutoff {
			out = append(out, ev)
		}
		if len(out) >= 5 {
			break
		}
	}
	return out
}

func activeNewsEvent(events []NewsEvent, now time.Time, before, after time.Duration) (NewsEvent, bool) {
	ts := now.Unix()
	for _, ev := range events {
		if ts >= ev.Unix-int64(before.Seconds()) && ts <= ev.Unix+int64(after.Seconds()) {
			return ev, true
		}
	}
	return NewsEvent{}, false
}

func (e *Engine) newsModeLocked() string {
	return normalizeNewsMode(e.newsMode)
}

func (e *Engine) newsBlocksXAUEntryLocked(now time.Time) (bool, string) {
	mode := e.newsModeLocked()
	if mode == NewsModeOff {
		return false, ""
	}
	if mode == NewsModeShield {
		if ev, ok := activeNewsEvent(e.newsEvents, now, newsShieldWindow, newsShieldWindow); ok {
			return true, "Escudo ativo — pausando entradas por notícia · " + ev.Title
		}
		return false, ""
	}
	// Caçador: segura entradas especulativas de 2 min antes até 10 min depois.
	if ev, ok := activeNewsEvent(e.newsEvents, now, newsHunterArm, newsHunterFireFor); ok {
		if e.newsFiredKey == newsEventKey(ev) {
			return true, "Caçador disparado · " + ev.Title
		}
		return true, "Caçador armado — aguardando estouro · " + ev.Title
	}
	return false, ""
}

func (e *Engine) newsStatusLocked(now time.Time) NewsStatus {
	mode := e.newsModeLocked()
	st := NewsStatus{Mode: mode, Events: upcomingNews(e.newsEvents, now), Badge: "Radar de notícias"}
	if e.news != nil {
		st.LastError = e.news.lastErr
		if !e.news.fetchedAt.IsZero() {
			st.UpdatedAt = e.news.fetchedAt.Unix()
		}
	}
	items, fetched, cerr := sharedCryptoNews.snapshot(now)
	if len(items) > 24 {
		st.Crypto = items[:24]
	} else {
		st.Crypto = items
	}
	if !fetched.IsZero() {
		st.CryptoAt = fetched.Unix()
	}
	st.CryptoErr = cerr
	if high, why := marketRiskHigh(items, now); high {
		st.MarketRisk = "Risco de mercado alto"
		if why != "" {
			st.MarketRisk += " · " + why
		}
	}
	if len(st.Events) > 0 {
		st.NextTitle = st.Events[0].Title
		st.NextUnix = st.Events[0].Unix
	}
	switch mode {
	case NewsModeShield:
		if _, msg := e.newsBlocksXAUEntryLocked(now); msg != "" {
			st.Badge = "Escudo ativo — pausando entradas por notícia"
		} else {
			st.Badge = "Escudo"
		}
	case NewsModeHunter:
		if ev, ok := activeNewsEvent(e.newsEvents, now, newsHunterArm, newsHunterFireFor); ok {
			if e.newsFiredKey == newsEventKey(ev) {
				st.Badge = "Caçador disparado"
			} else {
				st.Badge = "Caçador armado — aguardando estouro"
			}
		} else {
			st.Badge = "Caçador"
		}
	default:
		st.Badge = "Desligado"
	}
	if st.MarketRisk != "" && mode != NewsModeOff && !strings.Contains(st.Badge, "ativo") && !strings.Contains(st.Badge, "armado") && !strings.Contains(st.Badge, "disparado") {
		st.Badge = st.MarketRisk
	}
	return st
}

func (e *Engine) SetNewsMode(mode string) {
	e.mu.Lock()
	e.newsMode = normalizeNewsMode(mode)
	e.saveStateLocked()
	e.mu.Unlock()
}

func (e *Engine) maybeRecordNewsReference(price float64, now time.Time) {
	if price <= 0 || e.newsModeLocked() != NewsModeHunter {
		return
	}
	ev, ok := activeNewsEvent(e.newsEvents, now, newsHunterArm, 0)
	if !ok || now.Unix() >= ev.Unix {
		return
	}
	key := newsEventKey(ev)
	if e.newsRefKey != key || e.newsRefPrice <= 0 {
		e.newsRefKey = key
		e.newsRefPrice = price
	}
}

// maybeFireNewsHunter opens XAUUSD in the breakout direction after a high-impact release.
func (e *Engine) maybeFireNewsHunter(price float64) {
	if price <= 0 {
		return
	}
	now := profitNow()
	e.mu.Lock()
	e.maybeRecordNewsReference(price, now)
	if e.newsModeLocked() != NewsModeHunter || !e.running {
		e.mu.Unlock()
		return
	}
	ev, ok := activeNewsEvent(e.newsEvents, now, 0, newsHunterFireFor)
	if !ok || now.Unix() < ev.Unix {
		e.mu.Unlock()
		return
	}
	key := newsEventKey(ev)
	if e.newsFiredKey == key || e.newsRefKey != key || e.newsRefPrice <= 0 {
		e.mu.Unlock()
		return
	}
	movePct := (price - e.newsRefPrice) / e.newsRefPrice * 100
	last := e.newsLastPrice
	e.newsLastPrice = price
	if movePct < newsBreakoutPct && movePct > -newsBreakoutPct {
		e.mu.Unlock()
		return
	}
	if last > 0 {
		if movePct > 0 && price <= last {
			e.mu.Unlock()
			return
		}
		if movePct < 0 && price >= last {
			e.mu.Unlock()
			return
		}
	}
	if e.hasPositionLocked("XAUUSD") {
		e.mu.Unlock()
		return
	}
	side := SideLong
	if movePct < 0 {
		side = SideShort
	}
	prof := profileFor(e.profile)
	amount := positionSizeUSD(e.equityLocked(), e.cashUSD, prof)
	e.newsHunterBypass = true
	e.mu.Unlock()

	sl := 0.18
	tok, _ := findToken("XAUUSD")
	_, err := e.executeOpen(tok, side, amount, "CAÇADOR DE NOTÍCIA", fmt.Sprintf("%s · estouro %.2f%%", ev.Title, movePct), sl, sl*1.6, 0.12, 0.06, 30, price)
	e.mu.Lock()
	e.newsHunterBypass = false
	if err == nil {
		e.newsFiredKey = key
		e.banner = BannerState{Kind: "buy", Text: "Caçador disparado · " + side + " XAUUSD · " + ev.Title, TS: nowUnix()}
		e.saveStateLocked()
	}
	e.mu.Unlock()
}

func registerNewsRoutes(mux *http.ServeMux, desk *Desk) {
	mux.HandleFunc("/api/news/calendar", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		desk.refreshNewsCalendar()
		engine := desk.Active()
		engine.mu.Lock()
		st := engine.newsStatusLocked(profitNow())
		engine.mu.Unlock()
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("/api/news/mode", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido"})
			return
		}
		desk.SetNewsMode(body.Mode)
		writeJSON(w, http.StatusOK, desk.Status())
	})
	mux.HandleFunc("/api/news/crypto", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		desk.Active().kickCryptoNews()
		engine := desk.Active()
		engine.mu.Lock()
		st := engine.newsStatusLocked(profitNow())
		engine.mu.Unlock()
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("/api/news/cryptopanic", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido"})
			return
		}
		sharedCryptoNews.setToken(body.Token)
		sharedCryptoNews.mu.Lock()
		sharedCryptoNews.fetchedAt = time.Time{}
		sharedCryptoNews.mu.Unlock()
		desk.Active().kickCryptoNews()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "configured": strings.TrimSpace(body.Token) != ""})
	})
}
