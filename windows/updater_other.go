//go:build !windows

package main

import "errors"

func selfUpdateSupported() bool { return false }

func launchUpdater(batPath string) error {
	return errors.New("a atualização automática só funciona no Windows")
}
