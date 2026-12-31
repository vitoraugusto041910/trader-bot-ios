package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	cryptoNewsRefresh   = 7 * time.Minute
	cryptoNewsCacheAge  = 48 * time.Hour
	cryptoNewsTradeAge  = 6 * time.Hour
	cryptoNewsFetchTO   = 8 * time.Second
	cryptoNewsUserAgent = "SolanaTraderDesktop/4.13"
)

// CryptoNewsFeed is a public RSS/Atom source. No API key.
type CryptoNewsFeed struct {
	Name string
	URL  string
}

var cryptoNewsFeeds = []CryptoNewsFeed{
	{Name: "CoinDesk", URL: "https://www.coindesk.com/arc/outboundfeeds/rss/"},
	{Name: "Cointelegraph", URL: "https://cointelegraph.com/rss"},
	{Name: "The Block", URL: "https://www.theblock.co/rss.xml"},
	{Name: "Decrypt", URL: "https://decrypt.co/feed"},
	{Name: "Solana Status", URL: "https://status.solana.com/history.rss"},
	{Name: "Blockworks", URL: "https://blockworks.com/feed"},
	{Name: "Rekt", URL: "https://rekt.news/feed"},
}

type CryptoAsset struct {
	Symbol string
	Name   string
}

var coreCryptoAssets = []CryptoAsset{
	{Symbol: "SOL", Name: "solana"},
	{Symbol: "WIF", Name: "dogwifhat"},
	{Symbol: "FARTCOIN", Name: "fartcoin"},
	{Symbol: "BOME", Name: "book of meme"},
	{Symbol: "BONK", Name: "bonk"},
	{Symbol: "POPCAT", Name: "popcat"},
	{Symbol: "MEW", Name: "cat in a dogs world"},
	{Symbol: "JUP", Name: "jupiter"},
	{Symbol: "RAY", Name: "raydium"},
	{Symbol: "BTC", Name: "bitcoin"},
	{Symbol: "ETH", Name: "ethereum"},
}

type CryptoNewsItem struct {
	ID         string   `json:"id"`
	Source     string   `json:"source"`
	Title      string   `json:"title"`
	URL        string   `json:"url"`
	Published  int64    `json:"published"`
	Assets     []string `json:"assets"`
	Impact     int      `json:"impact"`
	Decayed    float64  `json:"decayed"`
	Confidence float64  `json:"confidence"`
	Tone       string   `json:"tone"`
	Kind       string   `json:"kind,omitempty"`
	MarketRisk bool     `json:"market_risk,omitempty"`
}

type cryptoNewsStore struct {
	mu        sync.Mutex
	items     []CryptoNewsItem
	fetchedAt time.Time
	lastErr   string
	inFlight  bool
	token     string
	client    *http.Client
	feeds     []CryptoNewsFeed
}

var sharedCryptoNews = &cryptoNewsStore{
	client: &http.Client{Timeout: cryptoNewsFetchTO},
	feeds:  cryptoNewsFeeds,
}

type rssChannel struct {
	Items []rssItem `xml:"item"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
	Description string `xml:"description"`
}

type atomFeed struct {
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Title   string     `xml:"title"`
	ID      string     `xml:"id"`
	Updated string     `xml:"updated"`
	Publish string     `xml:"published"`
	Summary string     `xml:"summary"`
	Links   []atomLink `xml:"link"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

type rssRoot struct {
	Channel rssChannel `xml:"channel"`
}

func parseFeedTime(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	layouts := []string{
		time.RFC1123Z,
		time.RFC1123,
		time.RFC3339,
		"Mon, 02 Jan 2006 15:04:05 MST",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts.UTC().Unix()
		}
	}
	return 0
}

func stripTags(s string) string {
	s = html.UnescapeString(s)
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func parseCryptoFeed(source string, body []byte) []CryptoNewsItem {
	var out []CryptoNewsItem
	var rss rssRoot
	if err := xml.Unmarshal(body, &rss); err == nil && len(rss.Channel.Items) > 0 {
		for _, it := range rss.Channel.Items {
			title := stripTags(it.Title)
			if title == "" {
				continue
			}
			link := strings.TrimSpace(it.Link)
			if link == "" {
				link = strings.TrimSpace(it.GUID)
			}
			out = append(out, CryptoNewsItem{
				Source: source, Title: title, URL: link,
				Published: parseFeedTime(it.PubDate),
			})
		}
		return out
	}
	var atom atomFeed
	if err := xml.Unmarshal(body, &atom); err == nil {
		for _, it := range atom.Entries {
			title := stripTags(it.Title)
			if title == "" {
				continue
			}
			link := ""
			for _, l := range it.Links {
				if l.Href != "" && (l.Rel == "" || l.Rel == "alternate") {
					link = l.Href
					break
				}
			}
			if link == "" && len(it.Links) > 0 {
				link = it.Links[0].Href
			}
			when := it.Publish
			if when == "" {
				when = it.Updated
			}
			out = append(out, CryptoNewsItem{
				Source: source, Title: title, URL: link,
				Published: parseFeedTime(when),
			})
		}
	}
	return out
}

func wordBoundaryMatch(text, word string) bool {
	word = strings.ToLower(strings.TrimSpace(word))
	if word == "" {
		return false
	}
	re := regexp.MustCompile(`(^|[^a-z0-9])` + regexp.QuoteMeta(word) + `([^a-z0-9]|$)`)
	return re.MatchString(strings.ToLower(text))
}

func assetMentioned(text string, asset CryptoAsset) bool {
	sym := strings.ToUpper(strings.TrimSpace(asset.Symbol))
	if sym == "" {
		return false
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "$"+strings.ToLower(sym)) {
		return true
	}
	name := strings.ToLower(strings.TrimSpace(asset.Name))
	if name != "" && name != strings.ToLower(sym) && len(name) >= 4 && wordBoundaryMatch(lower, name) {
		return true
	}
	// Short tickers need $TICKER or the full name. Longer tickers may match as a whole word.
	if len(sym) > 4 && wordBoundaryMatch(lower, strings.ToLower(sym)) {
		return true
	}
	return false
}

func mapNewsAssets(text string, extra []CryptoAsset) []string {
	seen := map[string]bool{}
	var out []string
	add := func(sym string) {
		sym = strings.ToUpper(strings.TrimSpace(sym))
		if sym == "" || seen[sym] {
			return
		}
		seen[sym] = true
		out = append(out, sym)
	}
	for _, asset := range coreCryptoAssets {
		if assetMentioned(text, asset) {
			add(asset.Symbol)
		}
	}
	for _, asset := range extra {
		if assetMentioned(text, asset) {
			add(asset.Symbol)
		}
	}
	sort.Strings(out)
	return out
}

type newsRule struct {
	kind   string
	tone   string
	impact int
	words  []string
}

var cryptoNewsRules = []newsRule{
	{kind: "exploit", tone: "bear", impact: -3, words: []string{"exploit", "exploited", "hack", "hacked", "hacker", "ataque hacker", "invasao", "invasão", "drained", "stolen funds"}},
	{kind: "rug", tone: "bear", impact: -3, words: []string{"rug pull", "rugpull", "rug-pull", "rugged"}},
	{kind: "delisting", tone: "bear", impact: -2, words: []string{"delist", "delisting", "delisted", "deslistagem"}},
	{kind: "depeg", tone: "bear", impact: -3, words: []string{"depeg", "depegged", "lost its peg", "perdeu a paridade"}},
	{kind: "outage", tone: "bear", impact: -2, words: []string{"outage", "halted", "halt", "network down", "mainnet down", "interrupcao", "interrupção", "rede parada", "degraded performance", "cluster instability"}},
	{kind: "lawsuit", tone: "bear", impact: -2, words: []string{"lawsuit", "sues", "sued", "sec charges", "sec lawsuit", "processo", "acao judicial", "ação judicial"}},
	{kind: "unlock", tone: "bear", impact: -1, words: []string{"token unlock", "unlocks", "desbloqueio"}},
	{kind: "whale", tone: "bear", impact: -2, words: []string{"whale dump", "whale sold", "whale sells", "baleia vendeu"}},
	{kind: "listing", tone: "bull", impact: 3, words: []string{"lists", "listing", "listed on", "listagem", "will list", "lists on"}},
	{kind: "etf", tone: "bull", impact: 3, words: []string{"etf approval", "etf approved", "approves etf", "aprova etf", "etf aprovado"}},
	{kind: "partnership", tone: "bull", impact: 2, words: []string{"partnership", "partners with", "parceria"}},
	{kind: "upgrade", tone: "bull", impact: 2, words: []string{"mainnet launch", "mainnet", "network upgrade", "upgrade"}},
	{kind: "buyback", tone: "bull", impact: 2, words: []string{"buyback", "buy back", "token burn", "burns", "recompra", "queima"}},
	{kind: "inflow", tone: "bull", impact: 1, words: []string{"inflow", "inflows", "etf inflow"}},
}

func classifyHeadline(title, source string, extra []CryptoAsset, now time.Time, published int64) CryptoNewsItem {
	text := strings.ToLower(stripTags(title))
	item := CryptoNewsItem{
		Source: source, Title: stripTags(title), Published: published,
		Assets: mapNewsAssets(title, extra), Tone: "neutral", Confidence: 0.35,
	}
	best := 0
	kind := ""
	tone := "neutral"
	for _, rule := range cryptoNewsRules {
		for _, w := range rule.words {
			if strings.Contains(text, w) {
				if absInt(rule.impact) > absInt(best) || (absInt(rule.impact) == absInt(best) && rule.tone == "bear") {
					best = rule.impact
					kind = rule.kind
					tone = rule.tone
				}
				break
			}
		}
	}
	// "SEC" alone is too broad; require a legal/enforcement companion.
	if best == 0 && wordBoundaryMatch(text, "sec") && (strings.Contains(text, "charge") || strings.Contains(text, "sue") || strings.Contains(text, "lawsuit") || strings.Contains(text, "investigat")) {
		best, kind, tone = -2, "lawsuit", "bear"
	}
	item.Impact = best
	item.Kind = kind
	item.Tone = tone
	if best != 0 {
		item.Confidence = 0.62
		if len(item.Assets) > 0 {
			item.Confidence += 0.18
		}
		if absInt(best) >= 3 {
			item.Confidence += 0.1
		}
		if item.Confidence > 0.95 {
			item.Confidence = 0.95
		}
	}
	if source == "Solana Status" {
		item.MarketRisk = !strings.Contains(text, "resolved") && !strings.Contains(strings.ToLower(title), "resolved")
		if item.MarketRisk && item.Impact > -2 {
			item.Impact = -2
			item.Tone = "bear"
			item.Kind = "outage"
			item.Confidence = 0.8
		}
		if !containsString(item.Assets, "SOL") {
			item.Assets = append(item.Assets, "SOL")
		}
	}
	item.Decayed = decayImpact(item.Impact, published, now)
	item.ID = newsItemID(item)
	return item
}

func decayImpact(impact int, published int64, now time.Time) float64 {
	if impact == 0 || published <= 0 {
		return float64(impact)
	}
	age := now.Sub(time.Unix(published, 0))
	if age < 0 {
		age = 0
	}
	if age >= cryptoNewsCacheAge {
		return 0
	}
	factor := 1 - age.Hours()/cryptoNewsCacheAge.Hours()
	if factor < 0.15 {
		factor = 0.15
	}
	return float64(impact) * factor
}

func newsItemID(item CryptoNewsItem) string {
	base := strings.ToLower(strings.TrimSpace(item.URL))
	if base == "" {
		base = strings.ToLower(item.Source + "|" + item.Title)
	}
	var b strings.Builder
	for _, r := range base {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	id := b.String()
	if len(id) > 80 {
		id = id[:80]
	}
	return id
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func containsString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func dedupeNews(items []CryptoNewsItem) []CryptoNewsItem {
	seen := map[string]bool{}
	out := make([]CryptoNewsItem, 0, len(items))
	for _, it := range items {
		key := it.ID
		if key == "" {
			key = newsItemID(it)
			it.ID = key
		}
		titleKey := strings.ToLower(strings.Join(strings.Fields(it.Title), " "))
		if seen[key] || seen[titleKey] {
			continue
		}
		seen[key] = true
		seen[titleKey] = true
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Published > out[j].Published })
	return out
}

func pruneNews(items []CryptoNewsItem, now time.Time) []CryptoNewsItem {
	cut := now.Add(-cryptoNewsCacheAge).Unix()
	out := items[:0]
	for _, it := range items {
		if it.Published == 0 || it.Published >= cut {
			out = append(out, it)
		}
	}
	return out
}

type cryptoNewsDecision struct {
	Block    bool
	Exit     bool
	Tighten  bool
	Boost    int
	Impact   int
	Headline string
	Reason   string
}

func itemMentions(item CryptoNewsItem, symbol string) bool {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "XAUUSD" || symbol == "" {
		return false
	}
	return containsString(item.Assets, symbol)
}

func recentNewsFor(items []CryptoNewsItem, symbol string, now time.Time) []CryptoNewsItem {
	cut := now.Add(-cryptoNewsTradeAge).Unix()
	var out []CryptoNewsItem
	for _, it := range items {
		if it.Published > 0 && it.Published < cut {
			continue
		}
		if itemMentions(it, symbol) {
			out = append(out, it)
		}
	}
	return out
}

func strongestNews(items []CryptoNewsItem) (CryptoNewsItem, bool) {
	if len(items) == 0 {
		return CryptoNewsItem{}, false
	}
	best := items[0]
	for _, it := range items[1:] {
		if absInt(it.Impact) > absInt(best.Impact) || (absInt(it.Impact) == absInt(best.Impact) && it.Published > best.Published) {
			best = it
		}
	}
	return best, true
}

func cryptoEntryDecision(mode, symbol string, items []CryptoNewsItem, now time.Time, technicalBuy bool) cryptoNewsDecision {
	mode = normalizeNewsMode(mode)
	var d cryptoNewsDecision
	if mode == NewsModeOff {
		return d
	}
	hit, ok := strongestNews(recentNewsFor(items, symbol, now))
	if !ok {
		return d
	}
	d.Impact = hit.Impact
	d.Headline = hit.Title
	if hit.Impact <= -1 && hit.Tone == "bear" {
		if mode == NewsModeShield || mode == NewsModeHunter {
			d.Block = true
			label := hit.Kind
			if label == "" {
				label = "risco"
			}
			d.Reason = "Escudo: notícia negativa — " + label + " em " + symbol + " · " + hit.Title
		}
		return d
	}
	if mode == NewsModeHunter && technicalBuy && hit.Impact >= 2 && hit.Tone == "bull" {
		d.Boost = 4
		if hit.Impact >= 3 {
			d.Boost = 6
		}
		d.Reason = "Caçador: catalisador positivo · " + hit.Title
	}
	return d
}

func cryptoPositionDecision(mode, symbol string, items []CryptoNewsItem, now time.Time) cryptoNewsDecision {
	mode = normalizeNewsMode(mode)
	var d cryptoNewsDecision
	if mode == NewsModeOff {
		return d
	}
	hit, ok := strongestNews(recentNewsFor(items, symbol, now))
	if !ok || hit.Tone != "bear" || hit.Impact > -2 {
		return d
	}
	d.Impact = hit.Impact
	d.Headline = hit.Title
	d.Tighten = true
	label := hit.Kind
	if label == "" {
		label = "risco"
	}
	d.Reason = "Escudo: notícia negativa — " + label + " em " + symbol + " · " + hit.Title
	if hit.Impact <= -3 || hit.Kind == "exploit" || hit.Kind == "rug" || hit.Kind == "delisting" || hit.Kind == "depeg" {
		d.Exit = true
	}
	return d
}

func marketRiskHigh(items []CryptoNewsItem, now time.Time) (bool, string) {
	cut := now.Add(-cryptoNewsTradeAge).Unix()
	riskN := 0
	headline := ""
	for _, it := range items {
		if it.Published > 0 && it.Published < cut {
			continue
		}
		if it.Source == "Solana Status" && it.MarketRisk {
			return true, it.Title
		}
		if it.Kind == "exploit" || it.Kind == "outage" || it.Kind == "depeg" {
			riskN++
			if headline == "" {
				headline = it.Title
			}
		}
	}
	if riskN >= 3 {
		return true, headline
	}
	return false, ""
}

func (s *cryptoNewsStore) snapshot(now time.Time) ([]CryptoNewsItem, time.Time, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := append([]CryptoNewsItem(nil), s.items...)
	for i := range items {
		items[i].Decayed = decayImpact(items[i].Impact, items[i].Published, now)
	}
	return items, s.fetchedAt, s.lastErr
}

func (s *cryptoNewsStore) setToken(token string) {
	s.mu.Lock()
	s.token = strings.TrimSpace(token)
	s.mu.Unlock()
}

func (s *cryptoNewsStore) kick(extra []CryptoAsset) {
	s.mu.Lock()
	if s.inFlight {
		s.mu.Unlock()
		return
	}
	if !s.fetchedAt.IsZero() && time.Since(s.fetchedAt) < cryptoNewsRefresh && s.lastErr == "" {
		s.mu.Unlock()
		return
	}
	if s.lastErr != "" && !s.fetchedAt.IsZero() && time.Since(s.fetchedAt) < 2*time.Minute {
		s.mu.Unlock()
		return
	}
	s.inFlight = true
	token := s.token
	feeds := append([]CryptoNewsFeed(nil), s.feeds...)
	client := s.client
	s.mu.Unlock()
	go func() {
		items, errText := fetchCryptoNews(client, feeds, token, extra, time.Now())
		s.mu.Lock()
		if len(items) > 0 || errText == "" {
			s.items = items
		}
		s.lastErr = errText
		s.fetchedAt = time.Now()
		s.inFlight = false
		s.mu.Unlock()
	}()
}

func fetchCryptoNews(client *http.Client, feeds []CryptoNewsFeed, token string, extra []CryptoAsset, now time.Time) ([]CryptoNewsItem, string) {
	if client == nil {
		client = &http.Client{Timeout: cryptoNewsFetchTO}
	}
	var collected []CryptoNewsItem
	var errs []string
	for _, feed := range feeds {
		body, err := fetchNewsURL(client, feed.URL)
		if err != nil {
			errs = append(errs, feed.Name)
			continue
		}
		parsed := parseCryptoFeed(feed.Name, body)
		for _, raw := range parsed {
			item := classifyHeadline(raw.Title, feed.Name, extra, now, raw.Published)
			item.URL = raw.URL
			item.ID = newsItemID(item)
			collected = append(collected, item)
		}
	}
	if token != "" {
		cp, err := fetchCryptoPanic(client, token, extra, now)
		if err != nil {
			errs = append(errs, "CryptoPanic")
		} else {
			collected = append(collected, cp...)
		}
	}
	collected = pruneNews(dedupeNews(collected), now)
	if len(collected) == 0 && len(errs) > 0 {
		return nil, "falha nas fontes: " + strings.Join(errs, ", ")
	}
	if len(errs) > 0 {
		return collected, "algumas fontes falharam: " + strings.Join(errs, ", ")
	}
	return collected, ""
}

func fetchNewsURL(client *http.Client, rawURL string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cryptoNewsFetchTO)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", cryptoNewsUserAgent)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml, */*")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}

type cryptoPanicResp struct {
	Results []struct {
		Title     string `json:"title"`
		URL       string `json:"url"`
		Published string `json:"published_at"`
		Votes     struct {
			Positive int `json:"positive"`
			Negative int `json:"negative"`
		} `json:"votes"`
		Currencies []struct {
			Code  string `json:"code"`
			Title string `json:"title"`
		} `json:"currencies"`
	} `json:"results"`
}

func fetchCryptoPanic(client *http.Client, token string, extra []CryptoAsset, now time.Time) ([]CryptoNewsItem, error) {
	u := "https://cryptopanic.com/api/v1/posts/?auth_token=" + url.QueryEscape(token) + "&public=true"
	body, err := fetchNewsURL(client, u)
	if err != nil {
		return nil, err
	}
	var parsed cryptoPanicResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	var out []CryptoNewsItem
	for _, row := range parsed.Results {
		item := classifyHeadline(row.Title, "CryptoPanic", extra, now, parseFeedTime(row.Published))
		item.URL = row.URL
		for _, c := range row.Currencies {
			code := strings.ToUpper(strings.TrimSpace(c.Code))
			if code != "" && !containsString(item.Assets, code) {
				item.Assets = append(item.Assets, code)
			}
		}
		if row.Votes.Negative > row.Votes.Positive+2 && item.Impact > -1 {
			item.Impact = -1
			item.Tone = "bear"
			item.Kind = "sentiment"
		}
		if row.Votes.Positive > row.Votes.Negative+2 && item.Impact < 1 {
			item.Impact = 1
			item.Tone = "bull"
			item.Kind = "sentiment"
		}
		item.Decayed = decayImpact(item.Impact, item.Published, now)
		item.ID = newsItemID(item)
		out = append(out, item)
	}
	return out, nil
}

func (e *Engine) cryptoAssetsLocked() []CryptoAsset {
	var extra []CryptoAsset
	seen := map[string]bool{}
	for _, a := range coreCryptoAssets {
		seen[a.Symbol] = true
	}
	add := func(sym, name string) {
		sym = strings.ToUpper(strings.TrimSpace(sym))
		if sym == "" || seen[sym] {
			return
		}
		seen[sym] = true
		extra = append(extra, CryptoAsset{Symbol: sym, Name: name})
	}
	for _, tok := range e.universeTokensLocked() {
		add(tok.Symbol, "")
	}
	for _, cand := range e.dexMeta {
		add(cand.Symbol, cand.Name)
	}
	for _, pos := range e.positions {
		add(pos.Symbol, "")
	}
	return extra
}

func (e *Engine) kickCryptoNews() {
	e.mu.RLock()
	extra := e.cryptoAssetsLocked()
	e.mu.RUnlock()
	sharedCryptoNews.kick(extra)
}

func (e *Engine) cryptoNewsSnapshot() []CryptoNewsItem {
	items, _, _ := sharedCryptoNews.snapshot(time.Now())
	return items
}
