package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// readBody implements git's -m / -F pair: mutually exclusive, and -F - reads
// standard input. Repeated -m options become separate paragraphs, as they do in
// git; repeated -F options use the last file, which is also what git does.
func readBody(f *flags) (string, error) {
	msgs, files := f.all("message"), f.all("file")
	if len(msgs) > 0 && len(files) > 0 {
		return "", usagef("options '-m' and '-F' cannot be used together")
	}
	if len(files) > 0 {
		file := files[len(files)-1]
		if file == "-" {
			b, err := io.ReadAll(os.Stdin)
			return string(b), err
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("cannot read %s: %w", file, err)
		}
		return string(b), nil
	}
	if len(msgs) > 0 {
		var b strings.Builder
		for i, msg := range msgs {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(msg)
			if !strings.HasSuffix(msg, "\n") {
				b.WriteByte('\n')
			}
		}
		return b.String(), nil
	}
	return "", nil
}
