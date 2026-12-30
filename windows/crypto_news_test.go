package main

import (
	"strings"
	"testing"
	"time"
)

func TestClassifierExploitIsBearish(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	item := classifyHeadline("Solana bridge exploit drains $40M", "Rekt", nil, now, now.Unix())
	if item.Tone != "bear" || item.Impact > -2 || item.Kind != "exploit" {
		t.Fatalf("exploit deveria ser bearish: %+v", item)
	}
	if !containsString(item.Assets, "SOL") {
		t.Fatalf("deveria marcar SOL: %+v", item.Assets)
	}
}

func TestClassifierListingIsBullish(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	item := classifyHeadline("Binance will list $WIF this week", "CoinDesk", nil, now, now.Unix())
	if item.Tone != "bull" || item.Impact < 2 || item.Kind != "listing" {
		t.Fatalf("listagem deveria ser bullish: %+v", item)
	}
	if !containsString(item.Assets, "WIF") {
		t.Fatalf("deveria marcar WIF: %+v", item.Assets)
	}
}

func TestShortTickerDoesNotFalsePositive(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	item := classifyHeadline("The cat gave a small mew during the ray of sun", "Decrypt", nil, now, now.Unix())
	if containsString(item.Assets, "MEW") || containsString(item.Assets, "RAY") || containsString(item.Assets, "SOL") {
		t.Fatalf("ticker curto sem $ ou nome completo não pode marcar: %+v", item.Assets)
	}
	named := classifyHeadline("Raydium rolls out a new pool", "Decrypt", nil, now, now.Unix())
	if !containsString(named.Assets, "RAY") {
		t.Fatalf("nome completo Raydium deveria marcar RAY: %+v", named.Assets)
	}
	cash := classifyHeadline("$MEW jumps after the listing", "Cointelegraph", nil, now, now.Unix())
	if !containsString(cash.Assets, "MEW") {
		t.Fatalf("$MEW deveria marcar MEW: %+v", cash.Assets)
	}
}

func TestEscudoBlocksBearishAndCacadorNeedsChart(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	bear := classifyHeadline("Jupiter exploit hits Solana users", "The Block", nil, now, now.Add(-30*time.Minute).Unix())
	bull := classifyHeadline("Coinbase listing for $BONK confirmed", "CoinDesk", nil, now, now.Add(-20*time.Minute).Unix())
	items := []CryptoNewsItem{bear, bull}

	blocked := cryptoEntryDecision(NewsModeShield, "JUP", items, now, true)
	if !blocked.Block || !strings.Contains(blocked.Reason, "Escudo: notícia negativa") || !strings.Contains(blocked.Reason, "exploit") {
		t.Fatalf("Escudo deveria bloquear: %+v", blocked)
	}

	off := cryptoEntryDecision(NewsModeOff, "JUP", items, now, true)
	if off.Block || off.Boost != 0 {
		t.Fatalf("Desligado não pode interferir: %+v", off)
	}

	newsOnly := cryptoEntryDecision(NewsModeHunter, "BONK", items, now, false)
	if newsOnly.Block || newsOnly.Boost != 0 {
		t.Fatalf("Caçador não pode comprar só pela notícia: %+v", newsOnly)
	}

	confirmed := cryptoEntryDecision(NewsModeHunter, "BONK", items, now, true)
	if confirmed.Block || confirmed.Boost <= 0 || !strings.Contains(confirmed.Reason, "Caçador") {
		t.Fatalf("Caçador deveria reforçar entrada já confirmada: %+v", confirmed)
	}

	exit := cryptoPositionDecision(NewsModeShield, "JUP", items, now)
	if !exit.Exit || !strings.Contains(exit.Reason, "JUP") {
		t.Fatalf("exploit aberto deveria sair cedo: %+v", exit)
	}
}

func TestMarketRiskFromSolanaIncidentAndCluster(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	incident := classifyHeadline("Mainnet Beta Outage", "Solana Status", nil, now, now.Unix())
	incident.MarketRisk = true
	high, why := marketRiskHigh([]CryptoNewsItem{incident}, now)
	if !high || why == "" {
		t.Fatalf("incidente Solana deveria elevar o risco: %v %s", high, why)
	}
	resolved := classifyHeadline("Mainnet Beta Outage resolved", "Solana Status", nil, now, now.Unix())
	if resolved.MarketRisk {
		t.Fatalf("incidente resolvido não deveria contar: %+v", resolved)
	}
}

func TestParseRSSAndAtom(t *testing.T) {
	rss := []byte(`<?xml version="1.0"?><rss><channel><item><title>Solana upgrade goes live</title><link>https://example.com/a</link><pubDate>Tue, 30 Dec 2026 12:00:00 +0000</pubDate></item></channel></rss>`)
	got := parseCryptoFeed("CoinDesk", rss)
	if len(got) != 1 || got[0].Title != "Solana upgrade goes live" || got[0].Published == 0 {
		t.Fatalf("rss: %+v", got)
	}
	atom := []byte(`<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><entry><title>Bitcoin ETF approved</title><link href="https://example.com/b" rel="alternate"/><published>2026-12-30T12:00:00Z</published></entry></feed>`)
	got = parseCryptoFeed("Blockworks", atom)
	if len(got) != 1 || got[0].URL != "https://example.com/b" {
		t.Fatalf("atom: %+v", got)
	}
}
