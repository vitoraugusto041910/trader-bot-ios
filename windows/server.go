package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
)

//go:embed ui/index.html
var uiFS embed.FS

func startHTTPServer(desk *Desk, port int) (string, *http.Server, error) {
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		data, err := uiFS.ReadFile("ui/index.html")
		if err != nil {
			http.Error(w, "UI missing", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})

	registerUpdateRoutes(mux, desk)
	registerMT5Routes(mux, desk)
	registerMEXCRoutes(mux, desk)
	registerCapitalRoutes(mux, desk)
	registerDexRoutes(mux, desk)
	registerProfitRoutes(mux, desk)
	registerTradeModeRoutes(mux, desk)
	registerPhantomRoutes(mux, desk)
	registerNewsRoutes(mux, desk)
	registerJournalRoutes(mux, desk)

	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, desk.Status())
	})

	mux.HandleFunc("/api/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		desk.Start()
		writeJSON(w, http.StatusOK, desk.Status())
	})

	mux.HandleFunc("/api/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		desk.Stop()
		writeJSON(w, http.StatusOK, desk.Status())
	})

	mux.HandleFunc("/api/mode", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := desk.SetMode(body.Mode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})

	mux.HandleFunc("/api/profile", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Profile string `json:"profile"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := desk.SetProfile(body.Profile); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})

	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, desk.Status())
	})

	// v3.2: alavancagem configurável do XAUUSD {"leverage": 0|5|10|20|50|100|1000}
	mux.HandleFunc("/api/leverage", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Leverage *float64 `json:"leverage"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido: " + err.Error()})
			return
		}
		if body.Leverage == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "informe leverage (0 = Auto, 5, 10, 20, 50, 100 ou 1000)"})
			return
		}
		if err := desk.SetForexLeverage(*body.Leverage); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})

	mux.HandleFunc("/api/pump", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, desk.Active().pumpSettings())
			return
		}
		var body PumpSettings
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "json inválido"})
			return
		}
		eng := desk.Active()
		eng.mu.Lock()
		eng.pumpCfg = normalizePumpSettings(body)
		eng.mu.Unlock()
		writeJSON(w, http.StatusOK, eng.pumpSettings())
	})
	mux.HandleFunc("/api/universe", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Universe string `json:"universe"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := desk.SetUniverse(body.Universe); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})

	mux.HandleFunc("/api/radar/select", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Symbol string `json:"symbol"`
			Venue  string `json:"venue"`
			Mint   string `json:"mint"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "json invÃ¡lido"})
			return
		}
		if _, err := desk.Active().SelectRadarAsset(body.Symbol, body.Venue, body.Mint); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})

	mux.HandleFunc("/api/market/live-tick", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Symbol string   `json:"symbol"`
			Mint   string   `json:"mint"`
			Price  float64  `json:"price"`
			Candles []Candle `json:"candles"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := desk.Active().ApplyPaperLiveTick(body.Symbol, body.Mint, body.Price, body.Candles); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})

	mux.HandleFunc("/api/run-now", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		go desk.RunCycle()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	mux.HandleFunc("/api/sim-buy", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Symbol    string  `json:"symbol"`
			AmountUSD float64 `json:"amount_usd"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if body.Symbol == "" {
			body.Symbol = "WIF"
		}
		// amount_usd omitido/<=0 => tamanho de mão do perfil ativo (v2.3)
		pos, err := desk.SimBuy(body.Symbol, body.AmountUSD)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "position": pos, "status": desk.Status()})
	})

	mux.HandleFunc("/api/sim-short", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Symbol    string  `json:"symbol"`
			AmountUSD float64 `json:"amount_usd"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if body.Symbol == "" {
			body.Symbol = "XAUUSD"
		}
		pos, err := desk.SimShort(body.Symbol, body.AmountUSD)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "position": pos, "status": desk.Status()})
	})

	mux.HandleFunc("/api/sim-close", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			PositionID string `json:"position_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		tr, err := desk.SimClose(body.PositionID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "trade": tr, "status": desk.Status()})
	})

	mux.HandleFunc("/api/reset", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// v2.4: corpo opcional {"starting_usd": n} também troca o saldo fictício antes de resetar.
		var body struct {
			StartingUSD *float64 `json:"starting_usd"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido: " + err.Error()})
				return
			}
		}
		if desk.balanceEditBlocked() {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "em Operação Real o saldo da MEXC não pode ser alterado nem resetado"})
			return
		}
		if body.StartingUSD != nil {
			if err := desk.SetStartingBalance(*body.StartingUSD); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
		} else {
			desk.Reset()
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})

	// v2.4: escolhe o saldo fictício inicial e reinicia a simulação com ele.
	mux.HandleFunc("/api/balance", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			StartingUSD *float64 `json:"starting_usd"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido: " + err.Error()})
			return
		}
		if body.StartingUSD == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "informe starting_usd"})
			return
		}
		if desk.balanceEditBlocked() {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "em Operação Real o saldo da MEXC não pode ser alterado"})
			return
		}
		if err := desk.SetStartingBalance(*body.StartingUSD); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, desk.Status())
	})

	var ln net.Listener
	var err error
	if port == 0 {
		// Try predictable local MT5 bridge port 8787 first; fallback to ephemeral port if occupied.
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", DefaultMT5Port))
		if err != nil {
			ln, err = net.Listen("tcp", "127.0.0.1:0")
		}
	} else {
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	}
	if err != nil {
		return "", nil, err
	}
	baseURL := "http://" + ln.Addr().String() + "/"
	desk.SetServerURL(baseURL)
	srv := &http.Server{Handler: mux}
	go func() {
		_ = srv.Serve(ln)
	}()
	return baseURL, srv, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
