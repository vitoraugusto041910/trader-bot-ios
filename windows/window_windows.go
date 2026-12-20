//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
)

func runWindow(url string, engine *Engine) {
	dataPath := ""
	if cfgDir, err := os.UserConfigDir(); err == nil {
		dataPath = filepath.Join(cfgDir, "SolanaTrader", "WebView2")
		_ = os.MkdirAll(dataPath, 0o755)
	}

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		DataPath:  dataPath,
		WindowOptions: webview2.WindowOptions{
			Title:  "Solana Trader · Simulação (PAPER)",
			Width:  520,
			Height: 880,
			Center: true,
		},
	})
	if w == nil {
		showMessageBox(
			"Solana Trader · WebView2 necessário",
			"Não foi possível abrir a janela nativa porque o Microsoft Edge WebView2 Runtime não está instalado neste Windows.\n\n"+
				"Instale o 'Microsoft Edge WebView2 Runtime' (gratuito da Microsoft) e abra o SolanaTrader.exe novamente.",
		)
		engine.Shutdown()
		return
	}
	defer func() {
		engine.Shutdown()
		w.Destroy()
	}()

	enableDarkTitleBar(w.Window())
	w.SetSize(520, 880, webview2.HintNone)
	w.Navigate(url)
	w.Run()
}

func enableDarkTitleBar(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	dwm := syscall.NewLazyDLL("dwmapi.dll")
	proc := dwm.NewProc("DwmSetWindowAttribute")
	if proc.Find() != nil {
		return
	}
	var useDark int32 = 1
	// Attribute 20 = DWMWA_USE_IMMERSIVE_DARK_MODE (Win10 2004+ / Win11)
	_, _, _ = proc.Call(uintptr(hwnd), 20, uintptr(unsafe.Pointer(&useDark)), unsafe.Sizeof(useDark))
	// Fallback attribute 19 for older Win10 builds
	_, _, _ = proc.Call(uintptr(hwnd), 19, uintptr(unsafe.Pointer(&useDark)), unsafe.Sizeof(useDark))
}

func showMessageBox(title, text string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	msgBox := user32.NewProc("MessageBoxW")
	tPtr, _ := syscall.UTF16PtrFromString(title)
	mPtr, _ := syscall.UTF16PtrFromString(text)
	// MB_OK | MB_ICONWARNING = 0x30
	_, _, _ = msgBox.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), 0x30)
}
