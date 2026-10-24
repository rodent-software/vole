package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// readBody implements git's -m / -F pair: mutually exclusive, and -F - reads
// standard input.
func readBody(f *flags) (string, error) {
	msg, file := f.one("message"), f.one("file")
	if msg != "" && file != "" {
		return "", usagef("options '-m' and '-F' cannot be used together")
	}
	switch {
	case file == "-":
		b, err := io.ReadAll(os.Stdin)
		return string(b), err
	case file != "":
		b, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("cannot read %s: %w", file, err)
		}
		return string(b), nil
	case msg != "":
		if !strings.HasSuffix(msg, "\n") {
			msg += "\n"
		}
		return msg, nil
	}
	return "", nil
}
