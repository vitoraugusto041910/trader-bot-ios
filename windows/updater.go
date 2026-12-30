package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// AppVersion é a versão deste executável. Comparada com version.json no GitHub pelo botão "↻ Atualizar".
const AppVersion = "4.12.0"

const (
	updateManifestURL  = "https://raw.githubusercontent.com/vitoraugusto041910/trader-bot-ios/main/version.json"
	defaultWindowsExe  = "https://github.com/vitoraugusto041910/trader-bot-ios/releases/download/latest/SolanaTrader.exe"
	minWindowsExeBytes = 1 << 20 // 1 MB
	maxWindowsExeBytes = 200 << 20
	newExeName         = "SolanaTrader.new.exe"
)

// VersionManifest espelha version.json na raiz do repositório.
type VersionManifest struct {
	Version       string `json:"version"`
	Notes         string `json:"notes"`
	IOSHTMLURL    string `json:"ios_html_url"`
	WindowsExeURL string `json:"windows_exe_url"`
	UpdatedAt     string `json:"updated_at"`
}

type UpdateCheckResult struct {
	OK             bool   `json:"ok"`
	CurrentVersion string `json:"currentVersion"`
	RemoteVersion  string `json:"remoteVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	Differs        bool   `json:"differs"`
	Notes          string `json:"notes"`
	DownloadURL    string `json:"downloadUrl"`
	Supported      bool   `json:"supported"`
	Message        string `json:"message,omitempty"`
}

func parseVersionManifest(data []byte) (VersionManifest, error) {
	var m VersionManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("version.json inválido: %w", err)
	}
	m.Version = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(m.Version), "v"))
	if m.Version == "" {
		return m, errors.New("version.json sem campo version")
	}
	for _, part := range strings.Split(m.Version, ".") {
		if _, err := strconv.Atoi(part); err != nil {
			return m, fmt.Errorf("versão remota inválida: %q", m.Version)
		}
	}
	if m.WindowsExeURL == "" {
		m.WindowsExeURL = defaultWindowsExe
	}
	return m, nil
}

// compareVersions compara "x.y.z" numericamente: -1 se a<b, 0 se iguais, 1 se a>b.
func compareVersions(a, b string) int {
	parse := func(s string) []int {
		s = strings.TrimPrefix(strings.TrimSpace(s), "v")
		var out []int
		for _, p := range strings.Split(s, ".") {
			n, _ := strconv.Atoi(strings.TrimSpace(p))
			out = append(out, n)
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		x, y := 0, 0
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}

// isValidWindowsExe confere tamanho mínimo e o cabeçalho PE "MZ".
func isValidWindowsExe(data []byte) error {
	if len(data) < minWindowsExeBytes {
		return fmt.Errorf("arquivo baixado muito pequeno (%d bytes)", len(data))
	}
	if len(data) < 2 || data[0] != 'M' || data[1] != 'Z' {
		return errors.New("arquivo baixado não é um executável Windows (sem cabeçalho MZ)")
	}
	return nil
}

func cacheBust(u string) string {
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	return u + sep + "t=" + strconv.FormatInt(time.Now().UnixMilli(), 10)
}

func httpGetBytes(ctx context.Context, u string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "SolanaTrader-Updater/"+AppVersion)
	req.Header.Set("Cache-Control", "no-cache")
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d ao baixar %s", resp.StatusCode, u)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func fetchManifest(ctx context.Context) (VersionManifest, error) {
	data, err := httpGetBytes(ctx, cacheBust(updateManifestURL), 1<<20)
	if err != nil {
		return VersionManifest{}, err
	}
	return parseVersionManifest(data)
}

func checkForUpdate(ctx context.Context) UpdateCheckResult {
	res := UpdateCheckResult{CurrentVersion: AppVersion, Supported: selfUpdateSupported()}
	m, err := fetchManifest(ctx)
	if err != nil {
		res.Message = "⚠ Sem conexão para atualizar"
		return res
	}
	res.OK = true
	res.RemoteVersion = m.Version
	res.Notes = m.Notes
	res.DownloadURL = m.WindowsExeURL
	res.HasUpdate = compareVersions(m.Version, AppVersion) > 0
	res.Differs = compareVersions(m.Version, AppVersion) != 0
	return res
}

// currentExecutablePath devolve o caminho real do .exe em execução.
func currentExecutablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Abs(exe)
}

// downloadNewExe baixa o executável novo para <pasta do exe>/SolanaTrader.new.exe e valida.
func downloadNewExe(ctx context.Context, downloadURL, exePath string) (string, error) {
	data, err := httpGetBytes(ctx, cacheBust(downloadURL), maxWindowsExeBytes)
	if err != nil {
		return "", err
	}
	if err := isValidWindowsExe(data); err != nil {
		return "", err
	}
	newPath := filepath.Join(filepath.Dir(exePath), newExeName)
	tmp := newPath + ".part"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return "", fmt.Errorf("não foi possível salvar em %s: %w", filepath.Dir(exePath), err)
	}
	_ = os.Remove(newPath)
	if err := os.Rename(tmp, newPath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return newPath, nil
}

// buildUpdateBatch gera o .bat que espera o processo antigo sair, troca o .exe e reabre o app.
func buildUpdateBatch(newExe, currentExe string) string {
	quote := func(p string) string { return strings.ReplaceAll(p, "%", "%%") }
	var b strings.Builder
	qt := "\""
	b.WriteString("@echo off\r\n")
	b.WriteString("set TRIES=0\r\n")
	b.WriteString(":retry\r\n")
	b.WriteString("ping 127.0.0.1 -n 2 > nul\r\n")
	b.WriteString("move /Y " + qt + quote(newExe) + qt + " " + qt + quote(currentExe) + qt + " > nul 2>&1\r\n")
	b.WriteString("if not errorlevel 1 goto done\r\n")
	b.WriteString("set /a TRIES+=1\r\n")
	b.WriteString("if %TRIES% LSS 15 goto retry\r\n")
	b.WriteString(":done\r\n")
	b.WriteString("if exist " + qt + quote(newExe) + qt + " goto fail\r\n")
	b.WriteString("start \"\" " + qt + quote(currentExe) + qt + "\r\n")
	b.WriteString("del \"%~f0\"\r\n")
	b.WriteString("exit /b 0\r\n")
	b.WriteString(":fail\r\n")
	b.WriteString("start \"\" " + qt + quote(currentExe) + qt + "\r\n")
	b.WriteString("del \"%~f0\"\r\n")
	return b.String()
}

func writeUpdateBatch(newExe, currentExe string) (string, error) {
	bat := filepath.Join(os.TempDir(), "traderbot_update.bat")
	if err := os.WriteFile(bat, []byte(buildUpdateBatch(newExe, currentExe)), 0o755); err != nil {
		return "", err
	}
	return bat, nil
}
