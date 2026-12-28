package healthbridge

import (
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"rsc.io/qr"

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/upload"
)

const (
	batchPath  = "/v1/batches"
	redeemPath = "/v1/pairing/redeem"
)

// CheckAddress tells whether the app could use this as the address of the server.
func CheckAddress(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(address, "?# ") {
		return errors.New("--url must look like https://name, without a user, query or fragment")
	}
	return nil
}

// Link returns what the app opens to pair, and the same as a QR code for a terminal.
//
// The app sends the secret back as it is and later compares the batch address in our answer
// with the one in the link, letter by letter. So the secret is the code and the address: the
// server needs no setting for its own name.
func Link(address, code, label string, expires time.Time) (link, code2D string, err error) {
	base := strings.TrimRight(address, "/")
	invitation, err := json.Marshal(map[string]string{
		"schema_id":         "health_bridge.receiver_pairing_invitation.v2",
		"schema_version":    "2.0.0",
		"label":             label,
		"receiver_url":      base + batchPath,
		"redeem_url":        base + redeemPath,
		"invitation_secret": code + "@" + base,
		"expires_at":        expires.UTC().Format(time.RFC3339),
	}, json.Deterministic(true))
	if err != nil {
		return "", "", err
	}
	link = "healthbridge://pair?payload=" + base64.RawURLEncoding.EncodeToString(invitation)
	c, err := qr.Encode(link, qr.L)
	if err != nil {
		return "", "", errors.New("the link is too long for a QR code, use a shorter address or label")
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

// What the app's own receiver accepts as a token made by the phone.
var (
	tokenPattern        = regexp.MustCompile(`^hb_[A-Za-z0-9_-]{43,253}$`)
	installationPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-4[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)
)

func redeem(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		refuse := func() { answer(w, http.StatusBadRequest, failure{"pairing_invitation_invalid"}) }
		body, err := upload.ReadBody(w, r, 4096)
		if errors.Is(err, upload.ErrTooLarge) {
			answer(w, http.StatusRequestEntityTooLarge, failure{"pairing_request_too_large"})
			return
		}
		var q struct {
			Secret       string `json:"invitation_secret"` // from a link
			Code         string `json:"invitation_code"`   // typed
			Installation string `json:"installation_id"`
			Token        string `json:"device_credential"`
			Platform     string `json:"platform"`
		}
		if err != nil || json.Unmarshal(body, &q, json.RejectUnknownMembers(true)) != nil ||
			(q.Secret == "") == (q.Code == "") || q.Platform != "ios" ||
			!tokenPattern.MatchString(q.Token) || !installationPattern.MatchString(q.Installation) {
			refuse()
			return
		}
		code, base := q.Code, ownAddress(r)
		if q.Secret != "" {
			code, base, _ = strings.Cut(q.Secret, "@")
		}
		p, err := identity.RedeemWithToken(r.Context(), pool, name, code, q.Token)
		if errors.Is(err, identity.ErrRejected) {
			refuse()
			return
		}
		var label string
		if err == nil {
			err = db.InTenant(r.Context(), pool, p.TenantID, func(tx pgx.Tx) error {
				return tx.QueryRow(r.Context(), "SELECT label FROM credential WHERE id = $1", p.DeviceID).Scan(&label)
			})
		}
		if err != nil {
			fault(w, "pair", fmt.Errorf("redeem: %w", err), "pairing_temporarily_unavailable")
			return
		}
		answer(w, http.StatusOK, map[string]string{
			"schema_id":      "health_bridge.receiver_pairing_completion.v1",
			"schema_version": "1.0.0",
			"label":          label,
			"receiver_url":   base + batchPath,
		})
	}
}

// ownAddress is the address a typed code was sent to. Only the sender sees the result, so a
// made-up header fools nobody else. Without a hint from the proxy it is HTTPS, because the
// server itself is never reachable for a phone.
func ownAddress(r *http.Request) string {
	scheme, host := "https", r.Host
	if r.Header.Get("X-Forwarded-Proto") == "http" {
		scheme = "http"
	}
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		host = h
	}
	return scheme + "://" + host
}
