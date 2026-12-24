//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd

package main

import "errors"

func isTerminal(_ int) bool { return false }

func readHiddenPassword(_ int) (string, error) {
	return "", errors.New("interactive password prompt unsupported on this OS; use REWIND_PASSPHRASE or --passphrase-file")
}
