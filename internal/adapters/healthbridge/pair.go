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

	"github.com/thereisnotime/vitalsink/internal/db"
	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/upload"
)

const (
	batchPath  = "/v1/batches"
	redeemPath = "/v1/pairing/redeem"
)

// checkAddress tells whether the app could use this as the address of the server.
func checkAddress(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(address, "?# ") {
		return errors.New("--url must look like https://name, without a user, query or fragment")
	}
	return nil
}

// Link returns what the app opens to pair.
//
// The app sends the secret back as it is and later compares the batch address in our answer
// with the one in the link, letter by letter. So the secret is the code and the address: the
// server needs no setting for its own name.
func Link(address, code, label string, expires time.Time) (string, error) {
	if err := checkAddress(address); err != nil {
		return "", err
	}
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
		return "", err
	}
	return "healthbridge://pair?payload=" + base64.RawURLEncoding.EncodeToString(invitation), nil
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
		p, err := identity.RedeemWithToken(r.Context(), pool, Name, code, q.Token)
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
