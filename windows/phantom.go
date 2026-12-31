package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	solMint              = "So11111111111111111111111111111111111111112"
	defaultSolanaRPC     = "https://api.mainnet-beta.solana.com"
	phantomDefaultMaxSOL = 0.05
)

type PhantomConfig struct {
	Mode          string  `json:"mode"`
	RPCURL        string  `json:"rpc_url"`
	SlippageBps   int     `json:"slippage_bps"`
	MaxSOL        float64 `json:"max_sol"`
	MaxPositions  int     `json:"max_positions"`
	ReserveSOL    float64 `json:"reserve_sol"`
	MaxImpactPct  float64 `json:"max_impact_pct"`
	PriorityFee   int     `json:"priority_lamports"`
	DailyLossSOL  float64 `json:"daily_loss_sol"`
	PublicKey     string  `json:"public_key,omitempty"`
	HasSecret     bool    `json:"has_secret,omitempty"`
	SecretMasked  string  `json:"secret_masked,omitempty"`
}

type phantomRuntime struct {
	mu     sync.Mutex
	secret ed25519.PrivateKey
	cfg    PhantomConfig
	path   string
}

var phantomWallet = &phantomRuntime{}

func normalizePhantom(cfg PhantomConfig) PhantomConfig {
	if cfg.Mode != "dedicated" {
		cfg.Mode = "dedicated" // Windows só opera no modo automático com carteira dedicada.
	}
	if !strings.HasPrefix(strings.ToLower(cfg.RPCURL), "https://") {
		cfg.RPCURL = defaultSolanaRPC
	}
	if cfg.SlippageBps <= 0 {
		cfg.SlippageBps = 300
	}
	if cfg.MaxSOL <= 0 {
		cfg.MaxSOL = phantomDefaultMaxSOL
	}
	if cfg.MaxPositions <= 0 {
		cfg.MaxPositions = 1
	}
	if cfg.ReserveSOL < 0.01 {
		cfg.ReserveSOL = 0.01
	}
	if cfg.MaxImpactPct <= 0 {
		cfg.MaxImpactPct = 3
	}
	if cfg.PriorityFee <= 0 {
		cfg.PriorityFee = 100000
	}
	if cfg.DailyLossSOL <= 0 {
		cfg.DailyLossSOL = 0.15
	}
	return cfg
}

func phantomStorePath() string {
	return filepath.Join(filepath.Dir(resolveStatePath()), "phantom.wallet")
}

func (p *phantomRuntime) load() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.path = phantomStorePath()
	raw, err := os.ReadFile(p.path)
	if err != nil {
		p.cfg = normalizePhantom(PhantomConfig{})
		return
	}
	plain, err := unprotectSecret(raw)
	if err != nil {
		p.cfg = normalizePhantom(PhantomConfig{})
		return
	}
	var stored struct {
		Secret string        `json:"secret"`
		Cfg    PhantomConfig `json:"cfg"`
	}
	if json.Unmarshal(plain, &stored) != nil {
		p.cfg = normalizePhantom(PhantomConfig{})
		return
	}
	p.cfg = normalizePhantom(stored.Cfg)
	if stored.Secret != "" {
		if key, err := parseSolanaSecret(stored.Secret); err == nil {
			p.secret = key
			p.cfg.PublicKey = base58Encode(key.Public().(ed25519.PublicKey))
			p.cfg.HasSecret = true
			p.cfg.SecretMasked = "•••• salva"
		}
	}
}

func (p *phantomRuntime) saveLocked() error {
	stored := map[string]any{"secret": "", "cfg": p.cfg}
	if len(p.secret) == ed25519.PrivateKeySize {
		stored["secret"] = base58Encode(p.secret)
	}
	plain, _ := json.Marshal(stored)
	sealed, err := protectSecret(plain)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p.path, sealed, 0o600)
}

func (p *phantomRuntime) status() PhantomConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	cfg := p.cfg
	cfg.HasSecret = len(p.secret) == ed25519.PrivateKeySize
	if cfg.HasSecret {
		cfg.SecretMasked = "•••• salva"
		cfg.PublicKey = base58Encode(p.secret.Public().(ed25519.PublicKey))
	}
	return cfg
}

func (p *phantomRuntime) ready() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.secret) == ed25519.PrivateKeySize
}

func parseSolanaSecret(b58 string) (ed25519.PrivateKey, error) {
	raw, err := base58Decode(strings.TrimSpace(b58))
	if err != nil {
		return nil, err
	}
	if len(raw) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(raw), nil
	}
	if len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("a chave dedicada precisa ser o export base58 da Phantom")
	}
	return ed25519.PrivateKey(raw), nil
}

func (p *phantomRuntime) importSecret(secret string, cfg PhantomConfig) error {
	key, err := parseSolanaSecret(secret)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.secret = key
	next := normalizePhantom(cfg)
	next.PublicKey = base58Encode(key.Public().(ed25519.PublicKey))
	next.HasSecret = true
	p.cfg = next
	return p.saveLocked()
}

func (p *phantomRuntime) updateSettings(cfg PhantomConfig) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := normalizePhantom(cfg)
	next.PublicKey = p.cfg.PublicKey
	next.HasSecret = len(p.secret) == ed25519.PrivateKeySize
	p.cfg = next
	return p.saveLocked()
}

func (p *phantomRuntime) remove() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.secret = nil
	p.cfg.PublicKey = ""
	p.cfg.HasSecret = false
	p.cfg.SecretMasked = ""
	_ = os.Remove(p.path)
	return nil
}

func (p *phantomRuntime) rpc(method string, params any) (json.RawMessage, error) {
	p.mu.Lock()
	url := p.cfg.RPCURL
	p.mu.Unlock()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("RPC Solana sem resposta")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var out struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return nil, fmt.Errorf("RPC Solana inválido")
	}
	if out.Error != nil {
		return nil, fmt.Errorf("RPC: %s", out.Error.Message)
	}
	return out.Result, nil
}

func (p *phantomRuntime) solBalance() (float64, error) {
	cfg := p.status()
	if cfg.PublicKey == "" {
		return 0, fmt.Errorf("carteira Phantom não configurada")
	}
	raw, err := p.rpc("getBalance", []any{cfg.PublicKey})
	if err != nil {
		return 0, err
	}
	var parsed struct {
		Value float64 `json:"value"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return 0, fmt.Errorf("saldo SOL inválido")
	}
	return parsed.Value / 1e9, nil
}

func jupiterQuote(input, output string, amount int64, slippage int) (map[string]any, error) {
	u := fmt.Sprintf("https://lite-api.jup.ag/swap/v1/quote?inputMint=%s&outputMint=%s&amount=%d&slippageBps=%d&swapMode=ExactIn", input, output, amount, slippage)
	resp, err := http.Get(u)
	if err != nil {
		return nil, fmt.Errorf("Jupiter sem cotação")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Jupiter quote HTTP %d", resp.StatusCode)
	}
	var quote map[string]any
	if json.Unmarshal(raw, &quote) != nil {
		return nil, fmt.Errorf("cotação Jupiter inválida")
	}
	return quote, nil
}

func (p *phantomRuntime) swap(input, output string, amount int64) (string, map[string]any, error) {
	p.mu.Lock()
	cfg := p.cfg
	key := append(ed25519.PrivateKey(nil), p.secret...)
	p.mu.Unlock()
	if len(key) != ed25519.PrivateKeySize {
		return "", nil, fmt.Errorf("carteira dedicada ausente")
	}
	quote, err := jupiterQuote(input, output, amount, cfg.SlippageBps)
	if err != nil {
		return "", nil, err
	}
	impact := math.Abs(phantomJSONFloat(quote["priceImpactPct"]))
	if impact <= 1 {
		impact *= 100
	}
	if impact > cfg.MaxImpactPct {
		return "", nil, fmt.Errorf("impacto de preço %.2f%% acima do limite", impact)
	}
	payload, _ := json.Marshal(map[string]any{
		"quoteResponse":             quote,
		"userPublicKey":             cfg.PublicKey,
		"wrapAndUnwrapSol":          true,
		"dynamicComputeUnitLimit":   true,
		"prioritizationFeeLamports": cfg.PriorityFee,
	})
	resp, err := http.Post("https://lite-api.jup.ag/swap/v1/swap", "application/json", bytes.NewReader(payload))
	if err != nil {
		return "", nil, fmt.Errorf("Jupiter swap sem resposta")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var swap struct {
		SwapTransaction string `json:"swapTransaction"`
	}
	if json.Unmarshal(raw, &swap) != nil || swap.SwapTransaction == "" {
		return "", nil, fmt.Errorf("Jupiter não devolveu a transação")
	}
	tx, err := base64.StdEncoding.DecodeString(swap.SwapTransaction)
	if err != nil {
		return "", nil, fmt.Errorf("transação Jupiter inválida")
	}
	signed, err := signSolanaTransaction(tx, key)
	if err != nil {
		return "", nil, err
	}
	sigRaw, err := p.rpc("sendTransaction", []any{base64.StdEncoding.EncodeToString(signed), map[string]any{"encoding": "base64"}})
	if err != nil {
		return "", nil, err
	}
	var sig string
	_ = json.Unmarshal(sigRaw, &sig)
	if sig == "" {
		return "", nil, fmt.Errorf("RPC não devolveu assinatura")
	}
	if err := p.confirm(sig); err != nil {
		return sig, quote, err
	}
	return sig, quote, nil
}

func (p *phantomRuntime) confirm(sig string) error {
	for i := 0; i < 20; i++ {
		raw, err := p.rpc("getSignatureStatuses", []any{[]string{sig}, map[string]any{"searchTransactionHistory": true}})
		if err == nil {
			var parsed struct {
				Value []struct {
					Err                any    `json:"err"`
					ConfirmationStatus string `json:"confirmationStatus"`
				} `json:"value"`
			}
			if json.Unmarshal(raw, &parsed) == nil && len(parsed.Value) > 0 && parsed.Value[0].Err == nil {
				st := parsed.Value[0].ConfirmationStatus
				if st == "confirmed" || st == "finalized" {
					return nil
				}
			}
			if json.Unmarshal(raw, &parsed) == nil && len(parsed.Value) > 0 && parsed.Value[0].Err != nil {
				return fmt.Errorf("transação falhou on-chain")
			}
		}
		time.Sleep(700 * time.Millisecond)
	}
	return fmt.Errorf("transação enviada, ainda sem confirmação")
}

func signSolanaTransaction(raw []byte, key ed25519.PrivateKey) ([]byte, error) {
	if len(raw) < 66 {
		return nil, fmt.Errorf("transação curta")
	}
	offset := 0
	count, n := readCompact(raw)
	offset += n
	if count < 1 || len(raw) < offset+64*count {
		return nil, fmt.Errorf("transação sem assinatura")
	}
	msg := raw[offset+64*count:]
	sig := ed25519.Sign(key, msg)
	out := append([]byte(nil), raw...)
	copy(out[offset:offset+64], sig)
	return out, nil
}

func readCompact(raw []byte) (int, int) {
	value, shift, n := 0, 0, 0
	for n < len(raw) {
		b := int(raw[n])
		n++
		value |= (b & 0x7f) << shift
		if b&0x80 == 0 {
			return value, n
		}
		shift += 7
	}
	return 0, n
}

func phantomJSONFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case string:
		var f float64
		fmt.Sscanf(n, "%f", &f)
		return f
	default:
		return 0
	}
}

const b58alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

func base58Encode(data []byte) string {
	zeros := 0
	for _, b := range data {
		if b == 0 {
			zeros++
		} else {
			break
		}
	}
	digits := make([]byte, len(data)*138/100+1)
	length := 0
	for _, b := range data {
		carry := int(b)
		i := 0
		for j := len(digits) - 1; j >= 0 && (carry != 0 || i < length); j-- {
			carry += 256 * int(digits[j])
			digits[j] = byte(carry % 58)
			carry /= 58
			i++
		}
		length = i
	}
	start := len(digits) - length
	for start < len(digits) && digits[start] == 0 {
		start++
	}
	var out strings.Builder
	for i := 0; i < zeros; i++ {
		out.WriteByte('1')
	}
	for start < len(digits) {
		out.WriteByte(b58alphabet[digits[start]])
		start++
	}
	return out.String()
}

func base58Decode(s string) ([]byte, error) {
	zeros := 0
	for _, ch := range s {
		if ch == '1' {
			zeros++
		} else {
			break
		}
	}
	bytesOut := make([]byte, len(s))
	length := 0
	for _, ch := range s {
		idx := strings.IndexRune(b58alphabet, ch)
		if idx < 0 {
			return nil, fmt.Errorf("base58 inválido")
		}
		carry := idx
		i := 0
		for j := len(bytesOut) - 1; j >= 0 && (carry != 0 || i < length); j-- {
			carry += 58 * int(bytesOut[j])
			bytesOut[j] = byte(carry % 256)
			carry /= 256
			i++
		}
		length = i
	}
	start := len(bytesOut) - length
	for start < len(bytesOut) && bytesOut[start] == 0 {
		start++
	}
	out := make([]byte, zeros+len(bytesOut)-start)
	copy(out[zeros:], bytesOut[start:])
	return out, nil
}
