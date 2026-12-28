package cli

import (
	"errors"
	"strings"

	"rsc.io/qr"

	"github.com/thereisnotime/vitalsink/internal/adapters/healthbridge"
	"github.com/thereisnotime/vitalsink/internal/adapters/healthlog"
	"github.com/thereisnotime/vitalsink/internal/pairing"
)

// pairingLink returns what a phone app opens to pair, and the same as a QR code.
func pairingLink(address, adapter, code, label string) (link, qrCode string, err error) {
	link, err = pairing.Link(address, adapter, code, label)
	if errors.Is(err, pairing.ErrNoLink) {
		err = errors.New("--url is only for the phone apps " + healthlog.Name + " and " + healthbridge.Name)
	}
	if err != nil {
		return "", "", err
	}
	c, err := pairing.QR(link)
	if err != nil {
		return "", "", err
	}
	return link, terminal(c), nil
}

// terminal draws two rows per line. It sets both colors, because a scanner needs dark
// squares on a light ground, whatever the theme is.
func terminal(c *qr.Code) string {
	const quiet = 3
	var b strings.Builder
	for y := -quiet; y < c.Size+quiet; y += 2 {
		b.WriteString("\x1b[30;107m")
		for x := -quiet; x < c.Size+quiet; x++ {
			switch top, bottom := c.Black(x, y), c.Black(x, y+1); {
			case top && bottom:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bottom:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}
