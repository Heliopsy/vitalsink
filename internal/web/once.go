package web

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"
)

// A code or a password is made by a POST and shown on the page after the redirect, so that
// reloading that page cannot make another one. In between it travels in a cookie: the
// database holds only hashes, and memory would not work with two copies of the service.
//
// The cookie is encrypted with the hash of the session token, for one page. So it is useless
// in another session, and nobody can plant one to have somebody pair with a foreign account.
const onceLifetime = time.Minute

func onceBox(v visitor) (cipher.AEAD, error) {
	block, err := aes.NewCipher(v.session)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func onceCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	c := cookie(r, value, maxAge) //nolint:gosec // the attributes are set in cookie
	c.Name += "-once"
	return c
}

// showOnce redirects to a page that can read data a single time with takeOnce.
func showOnce(w http.ResponseWriter, r *http.Request, v visitor, page string, data any) error {
	box, err := onceBox(v)
	if err != nil {
		return err
	}
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	sealed := box.Seal(nil, nil, b, []byte(page)) //nolint:gosec // the cipher makes a random nonce itself
	http.SetCookie(w, onceCookie(r, base64.RawURLEncoding.EncodeToString(sealed), int(onceLifetime.Seconds())))
	http.Redirect(w, r, page, http.StatusSeeOther)
	return nil
}

// takeOnce reports whether there was something to show, and forgets it.
func takeOnce(w http.ResponseWriter, r *http.Request, v visitor, page string, data any) (bool, error) {
	c, err := r.Cookie(onceCookie(r, "", 0).Name)
	if err != nil {
		return false, nil //nolint:nilerr // shown before, or never made
	}
	http.SetCookie(w, onceCookie(r, "", -1))
	box, err := onceBox(v)
	if err != nil {
		return false, err
	}
	sealed, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return false, nil //nolint:nilerr // not ours
	}
	b, err := box.Open(nil, nil, sealed, []byte(page))
	if err != nil {
		return false, nil //nolint:nilerr // from another session
	}
	return true, json.Unmarshal(b, data)
}
