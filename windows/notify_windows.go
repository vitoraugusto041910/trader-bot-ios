//go:build windows

package main

import (
	"fmt"
	"os/exec"
	"syscall"
)

func notifyDailyProfitTarget(target, pnl float64) {
	title := "Trader Bot — Meta diária batida!"
	body := fmt.Sprintf("Meta de $%.2f atingida (+$%.2f hoje). O bot foi pausado automaticamente.", target, pnl)
	script := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$n = New-Object System.Windows.Forms.NotifyIcon
$n.Icon = [System.Drawing.SystemIcons]::Information
$n.Visible = $true
$n.BalloonTipTitle = %q
$n.BalloonTipText = %q
$n.ShowBalloonTip(8000)
Start-Sleep -Seconds 8
$n.Dispose()
`, title, body)
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}
