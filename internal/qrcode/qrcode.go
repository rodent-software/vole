// Package qrcode renders enrollment links as QR codes for the browser and the
// command line. Encoding happens locally so a one-time token never reaches an
// external QR service.
package qrcode

import (
	"encoding/base64"
	"fmt"
	"strings"

	qr "rsc.io/qr"
)

// PNGDataURL returns the text encoded as a PNG data URL for an <img> element.
func PNGDataURL(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", fmt.Errorf("encode QR code: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG()), nil
}

// Terminal renders the text as a QR code using black foreground on white
// background so it scans on both light and dark terminal themes. Each terminal
// cell holds two vertical modules, matching the usual cell aspect ratio.
func Terminal(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", fmt.Errorf("encode QR code: %w", err)
	}
	const border = 4
	// Black foreground on white background for every row; the chosen block
	// character supplies the upper and lower module colour.
	const colours = "\x1b[30;47m"
	const reset = "\x1b[0m"
	var b strings.Builder
	for y := -border; y < code.Size+border; y += 2 {
		b.WriteString(colours)
		for x := -border; x < code.Size+border; x++ {
			top := code.Black(x, y)
			bottom := y+1 < code.Size+border && code.Black(x, y+1)
			switch {
			case top && bottom:
				b.WriteRune('█')
			case top:
				b.WriteRune('▀')
			case bottom:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteString(reset)
		b.WriteByte('\n')
	}
	return b.String(), nil
}
