//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

func selfUpdateSupported() bool { return true }

// launchUpdater inicia o .bat oculto e desanexado do processo atual.
func launchUpdater(batPath string) error {
	cmd := exec.Command("cmd.exe", "/C", batPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x00000008 | 0x00000200 | 0x08000000, // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW
	}
	return cmd.Start()
}
