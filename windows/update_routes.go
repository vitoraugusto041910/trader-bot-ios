package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"time"
)

var updateApplyMu sync.Mutex

func registerUpdateRoutes(mux *http.ServeMux, engine *Engine) {
	mux.HandleFunc("/api/update/check", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		writeJSON(w, http.StatusOK, checkForUpdate(ctx))
	})

	mux.HandleFunc("/api/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"version": AppVersion})
	})

	mux.HandleFunc("/api/update/apply", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !selfUpdateSupported() {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "A atualização automática só funciona no Windows"})
			return
		}
		if !updateApplyMu.TryLock() {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "Atualização já em andamento"})
			return
		}
		defer updateApplyMu.Unlock()

		var body struct {
			Force bool `json:"force"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)

		ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
		defer cancel()

		m, err := fetchManifest(ctx)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "currentVersion": AppVersion, "message": "⚠ Sem conexão para atualizar"})
			return
		}
		cmp := compareVersions(m.Version, AppVersion)
		if cmp == 0 && !body.Force {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": false, "currentVersion": AppVersion,
				"remoteVersion": m.Version, "notes": m.Notes, "message": "✓ Atualizado (v" + AppVersion + ")"})
			return
		}

		exePath, err := currentExecutablePath()
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "⚠ Não foi possível localizar o executável"})
			return
		}
		newPath, err := downloadNewExe(ctx, m.WindowsExeURL, exePath)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "currentVersion": AppVersion, "remoteVersion": m.Version,
				"message": "⚠ Falha ao baixar a atualização: " + err.Error()})
			return
		}
		bat, err := writeUpdateBatch(newPath, exePath)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "⚠ Não foi possível preparar a atualização: " + err.Error()})
			return
		}
		if err := launchUpdater(bat); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "⚠ Não foi possível iniciar a atualização: " + err.Error()})
			return
		}
		engine.FlushState()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": true, "currentVersion": AppVersion,
			"remoteVersion": m.Version, "notes": m.Notes, "message": "Atualizando e reiniciando..."})
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		go func() {
			time.Sleep(400 * time.Millisecond)
			engine.FlushState()
			os.Exit(0)
		}()
	})
}
