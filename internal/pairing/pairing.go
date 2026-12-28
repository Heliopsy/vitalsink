// Package pairing builds the links with which the phone apps pair.
package pairing

import (
	"errors"
	"time"

	"rsc.io/qr"

	"github.com/thereisnotime/vitalsink/internal/adapters/healthbridge"
	"github.com/thereisnotime/vitalsink/internal/adapters/healthlog"
	"github.com/thereisnotime/vitalsink/internal/identity"
)

// ErrNoLink is for adapters without a phone app.
var ErrNoLink = errors.New("only the phone apps " + healthlog.Name + " and " + healthbridge.Name + " have a link")

// Link returns what a phone app opens to pair. It contains the code.
func Link(address, adapter, code, label string) (string, error) {
	switch adapter {
	case healthlog.Name:
		return healthlog.PairingLink(address, code)
	case healthbridge.Name:
		return healthbridge.Link(address, code, label, time.Now().Add(identity.CodeLifetime))
	default:
		return "", ErrNoLink
	}
}

// QR returns the link as a QR code.
func QR(link string) (*qr.Code, error) {
	c, err := qr.Encode(link, qr.L)
	if err != nil {
		return nil, errors.New("the link is too long for a QR code, use a shorter address or label")
	}
	return c, nil
}
