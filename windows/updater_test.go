package main

import (
	"strings"
	"testing"
)

func TestParseVersionManifest(t *testing.T) {
	data := []byte(`{
  "version": "2.1.0",
  "notes": "Botão Atualizar",
  "ios_html_url": "https://raw.githubusercontent.com/vitoraugusto041910/trader-bot-ios/main/TraderBot/Resources/index.html",
  "windows_exe_url": "https://github.com/vitoraugusto041910/trader-bot-ios/releases/download/latest/SolanaTrader.exe",
  "updated_at": "2026-12-20T04:15:00-03:00"
}`)
	m, err := parseVersionManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "2.1.0" || !strings.HasSuffix(m.WindowsExeURL, "/latest/SolanaTrader.exe") || m.Notes == "" {
		t.Fatalf("manifest inesperado: %+v", m)
	}

	m2, err := parseVersionManifest([]byte(`{"version":"v2.2.0"}`))
	if err != nil || m2.Version != "2.2.0" || m2.WindowsExeURL != defaultWindowsExe {
		t.Fatalf("fallback/prefixo falhou: %+v %v", m2, err)
	}
	for _, bad := range []string{`{}`, `{"version":"abc"}`, `not json`, `{"version":"2.x.0"}`} {
		if _, err := parseVersionManifest([]byte(bad)); err == nil {
			t.Fatalf("esperava erro para %q", bad)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2.1.0", "2.1.0", 0},
		{"v2.1.0", "2.1.0", 0},
		{"2.1", "2.1.0", 0},
		{"2.2.0", "2.1.0", 1},
		{"2.1.1", "2.1.0", 1},
		{"3.0.0", "2.9.9", 1},
		{"2.10.0", "2.9.0", 1},
		{"2.0.0", "2.1.0", -1},
		{"1.9.0", "2.1.0", -1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q,%q)=%d, quer %d", c.a, c.b, got, c.want)
		}
	}
}

func TestIsValidWindowsExe(t *testing.T) {
	good := make([]byte, minWindowsExeBytes+10)
	good[0], good[1] = 'M', 'Z'
	if err := isValidWindowsExe(good); err != nil {
		t.Fatalf("exe válido rejeitado: %v", err)
	}
	small := []byte("MZ tiny")
	if err := isValidWindowsExe(small); err == nil {
		t.Fatal("arquivo pequeno deveria ser rejeitado")
	}
	html := make([]byte, minWindowsExeBytes+10)
	copy(html, "<!DOCTYPE html>")
	if err := isValidWindowsExe(html); err == nil {
		t.Fatal("HTML (404/erro) deveria ser rejeitado")
	}
	if err := isValidWindowsExe(nil); err == nil {
		t.Fatal("vazio deveria ser rejeitado")
	}
}

func TestBuildUpdateBatch(t *testing.T) {
	bat := buildUpdateBatch(`C:\Apps\SolanaTrader.new.exe`, `C:\Apps\SolanaTrader-v3.exe`)
	for _, want := range []string{
		"@echo off",
		`move /Y "C:\Apps\SolanaTrader.new.exe" "C:\Apps\SolanaTrader-v3.exe"`,
		`start "" "C:\Apps\SolanaTrader-v3.exe"`,
		`del "%~f0"`,
	} {
		if !strings.Contains(bat, want) {
			t.Errorf("bat sem %q:\n%s", want, bat)
		}
	}
	if !strings.Contains(bat, "\r\n") {
		t.Error("bat deveria usar CRLF")
	}
	pct := buildUpdateBatch(`C:\100%\a.new.exe`, `C:\100%\a.exe`)
	if !strings.Contains(pct, "100%%") {
		t.Error("'%' no caminho deveria ser escapado")
	}
}
