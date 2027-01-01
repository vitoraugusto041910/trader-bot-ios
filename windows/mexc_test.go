package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestMEXCSignGETAndPOST(t *testing.T) {
	c := NewMEXCClient("mx-key", "mx-secret")
	reqTime := "1718000000000"

	getParams := mexcQueryString(map[string]string{"symbol": "XAU_USDT", "b": "2", "a": "1"})
	if getParams != "a=1&b=2&symbol=XAU_USDT" {
		t.Fatalf("GET param string: %s", getParams)
	}
	gotGET := c.Sign(http.MethodGet, reqTime, getParams)
	mac := hmac.New(sha256.New, []byte("mx-secret"))
	_, _ = mac.Write([]byte("mx-key" + reqTime + getParams))
	wantGET := hex.EncodeToString(mac.Sum(nil))
	if gotGET != wantGET {
		t.Fatalf("GET signature %s != %s", gotGET, wantGET)
	}

	body := `{"leverage":1000,"openType":1,"symbol":"XAU_USDT"}`
	gotPOST := c.Sign(http.MethodPost, reqTime, body)
	mac = hmac.New(sha256.New, []byte("mx-secret"))
	_, _ = mac.Write([]byte("mx-key" + reqTime + body))
	wantPOST := hex.EncodeToString(mac.Sum(nil))
	if gotPOST != wantPOST {
		t.Fatalf("POST signature %s != %s", gotPOST, wantPOST)
	}
	if c.Sign(http.MethodGet, reqTime, "") == c.Sign(http.MethodPost, reqTime, body) {
		t.Fatal("GET vazio e POST não podem gerar a mesma assinatura")
	}
}

func mexcMockServer(t *testing.T, equity float64) (*httptest.Server, *[]string) {
	t.Helper()
	bodies := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/contract/detail":
			_, _ = w.Write([]byte(`{"success":true,"code":0,"data":{"symbol":"XAU_USDT","contractSize":0.001,"priceUnit":0.01,"minVol":1,"maxLeverage":1000,"apiAllowed":true}}`))
		case r.URL.Path == "/api/v1/contract/ticker":
			_, _ = w.Write([]byte(`{"success":true,"code":0,"data":{"symbol":"XAU_USDT","lastPrice":4000.123}}`))
		case r.URL.Path == "/api/v1/private/account/asset/USDT":
			if r.Header.Get("ApiKey") == "" || r.Header.Get("Signature") == "" || r.Header.Get("Request-Time") == "" {
				t.Errorf("asset sem cabeçalhos de assinatura")
			}
			_, _ = w.Write([]byte(`{"success":true,"code":0,"data":{"currency":"USDT","availableBalance":` + jsonNumber(equity) + `,"equity":` + jsonNumber(equity) + `}}`))
		case r.URL.Path == "/api/v1/private/position/open_positions":
			_, _ = w.Write([]byte(`{"success":true,"code":0,"data":[]}`))
		case r.URL.Path == "/api/v1/private/position/change_leverage" || r.URL.Path == "/api/v1/private/order/submit":
			raw, _ := io.ReadAll(r.Body)
			*bodies = append(*bodies, r.URL.Path+" "+string(raw))
			client := NewMEXCClient(r.Header.Get("ApiKey"), "mx-secret")
			want := client.Sign(http.MethodPost, r.Header.Get("Request-Time"), string(raw))
			if r.Header.Get("Signature") != want {
				t.Errorf("assinatura POST inválida em %s", r.URL.Path)
			}
			if r.URL.Path == "/api/v1/private/order/submit" {
				_, _ = w.Write([]byte(`{"success":true,"code":0,"data":"998877"}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"code":0}`))
		default:
			t.Errorf("rota inesperada %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, bodies
}

func jsonNumber(v float64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestMEXCTestConnectionMock(t *testing.T) {
	srv, _ := mexcMockServer(t, 250.5)
	c := NewMEXCClient("mx-key", "mx-secret")
	c.BaseURL = srv.URL
	c.HTTPClient = srv.Client()
	avail, equity, size, maxLev, err := c.TestConnection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if avail != 250.5 || equity != 250.5 || size != 0.001 || maxLev != 1000 {
		t.Fatalf("conexão: avail=%.2f equity=%.2f size=%.4f lev=%d", avail, equity, size, maxLev)
	}
}

func TestMEXCOpenMarketIsolatedVolumeAndStops(t *testing.T) {
	srv, bodies := mexcMockServer(t, 100)
	c := NewMEXCClient("mx-key", "mx-secret")
	c.BaseURL = srv.URL
	c.HTTPClient = srv.Client()

	vol, err := mexcContractVol(10, 1000, 4000, 0.001, 100)
	if err != nil {
		t.Fatal(err)
	}
	// $10 * 1000x = $10.000 nocional; 1 contrato = 4000 * 0.001 = $4; floor(10000/4) = 2500
	if vol != 2500 {
		t.Fatalf("volume esperado 2500, veio %d", vol)
	}

	res, err := c.OpenMarketOrder(context.Background(), "XAU_USDT", SideLong, 1000, 10, 1.8, 3.6)
	if err != nil {
		t.Fatal(err)
	}
	if res.OpenType != 1 || res.Vol < 1 || res.OrderID != "998877" {
		t.Fatalf("ordem: %+v", res)
	}
	// SL 1000x é apertado para 0.075%: 4000.123 * (1 - 0.00075) arredondado a 0.01
	wantSL := roundToUnit(4000.123*(1-0.075/100), 0.01)
	wantTP := roundToUnit(4000.123*(1+3.6/100), 0.01)
	if math.Abs(res.StopLossPrice-wantSL) > 1e-9 || math.Abs(res.TakeProfit-wantTP) > 1e-9 {
		t.Fatalf("SL/TP %.4f/%.4f, esperado %.4f/%.4f", res.StopLossPrice, res.TakeProfit, wantSL, wantTP)
	}
	if math.Abs(res.StopLossPrice*100-math.Round(res.StopLossPrice*100)) > 1e-6 {
		t.Fatalf("SL não está em 0.01: %.8f", res.StopLossPrice)
	}

	joined := strings.Join(*bodies, "\n")
	if !strings.Contains(joined, `"openType":1`) {
		t.Fatalf("margem isolada ausente: %s", joined)
	}
	if !strings.Contains(joined, `"type":5`) || !strings.Contains(joined, `"side":1`) {
		t.Fatalf("ordem a mercado LONG ausente: %s", joined)
	}
	if !strings.Contains(joined, `"leverage":1000`) {
		t.Fatalf("alavancagem ausente: %s", joined)
	}
}

func TestMEXCDailyLossLock(t *testing.T) {
	if mexcDailyLossHit(100, 96, 5) {
		t.Fatal("queda de 4% não deve travar com limite de 5%")
	}
	if !mexcDailyLossHit(100, 95, 5) {
		t.Fatal("queda de 5% deve travar novas aberturas")
	}
	e := &Engine{mexcCfg: normalizeMEXCConfig(MEXCConfig{MaxDailyLossPct: 5})}
	e.noteMEXCDayLocked(200)
	if e.mexcDayStartEquity != 200 {
		t.Fatalf("patrimônio inicial do dia: %.2f", e.mexcDayStartEquity)
	}
	if !mexcDailyLossHit(e.mexcDayStartEquity, 189, e.mexcCfg.MaxDailyLossPct) {
		t.Fatal("queda de 5.5% a partir do patrimônio inicial deve bloquear")
	}
}

func TestMEXCStatusMasksSecret(t *testing.T) {
	e := &Engine{
		statePath:     filepath.Join(t.TempDir(), "state.json"),
		pairs:         map[string]*PairSnapshot{},
		cooldownUntil: map[string]int64{},
		mexcCfg:       normalizeMEXCConfig(MEXCConfig{}),
		mexcClient:    NewMEXCClient("", ""),
	}
	desk := deskFromEngine(e)
	baseURL, srv, err := startHTTPServer(desk, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	secret := "super-secret-mexc-key"
	payload := `{"api_key":"abcd1234wxyz","secret_key":"` + secret + `","symbol":"XAU_USDT","live_enabled":false,"margin_pct":30,"max_daily_loss_pct":5}`
	resp, err := http.Post(baseURL+"api/mexc/config", "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("config HTTP %d: %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatal("POST /api/mexc/config devolveu a secret")
	}

	for _, path := range []string{"api/mexc/status", "api/state"} {
		r, err := http.Get(baseURL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		text := string(body)
		if strings.Contains(text, secret) || strings.Contains(text, `"secret_key"`) {
			t.Fatalf("%s vazou a secret: %s", path, text)
		}
		if !strings.Contains(text, `"has_secret":true`) || !strings.Contains(text, `"api_key_tail":"wxyz"`) {
			t.Fatalf("%s sem máscara esperada: %s", path, text)
		}
	}

	// Secret vazia no segundo POST mantém a chave salva.
	resp2, err := http.Post(baseURL+"api/mexc/config", "application/json", strings.NewReader(`{"api_key":"abcd1234wxyz","secret_key":"","live_enabled":true,"margin_pct":25}`))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	st := desk.real.MEXCStatus()
	if !st.HasSecret || st.LiveEnabled || st.MarginPct != 25 {
		t.Fatalf("secret deve permanecer salva e execu????o MEXC deve ficar desativada: %+v", st)
	}
}
