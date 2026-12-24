package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type passphraseOpts struct {
	file  string
	stdin bool
	flag  string
}

func resolvePassphrase(opts passphraseOpts) (string, error) {
	if opts.file != "" {
		data, err := os.ReadFile(opts.file)
		if err != nil {
			return "", fmt.Errorf("read passphrase file: %w", err)
		}
		p := strings.TrimSpace(string(data))
		if p == "" {
			return "", errors.New("passphrase file is empty")
		}
		return p, nil
	}

	if opts.stdin {
		r := bufio.NewReader(os.Stdin)
		line, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read passphrase from stdin: %w", err)
		}
		p := strings.TrimRight(line, "\r\n")
		if p == "" {
			return "", errors.New("empty passphrase on stdin")
		}
		return p, nil
	}

	if env := os.Getenv("REWIND_PASSPHRASE"); env != "" {
		return env, nil
	}

	if opts.flag != "" {
		fmt.Fprintln(os.Stderr, "warning: --passphrase is visible in process lists; prefer interactive prompt, REWIND_PASSPHRASE, or --passphrase-file")
		return opts.flag, nil
	}

	// Interactive hidden terminal prompt.
	fd := int(os.Stdin.Fd())
	if !isTerminal(fd) {
		return "", errors.New("passphrase required (set REWIND_PASSPHRASE, --passphrase-file, or --passphrase-stdin)")
	}
	fmt.Fprint(os.Stderr, "Enter vault passphrase: ")
	p, err := readHiddenPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("read passphrase: %w", err)
	}
	if p == "" {
		return "", errors.New("passphrase cannot be empty")
	}
	return p, nil
}
