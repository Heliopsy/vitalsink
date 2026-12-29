// Package push sends messages to browsers with Web Push: RFC 8030 for the delivery, RFC 8291
// for the encryption and RFC 8292 for the proof of who sends.
package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// A push service must take 4096 bytes, and the encryption adds up to 103 to the text.
	maxText = 3900
	// Services keep a message this long for a device that is off.
	keepFor = 24 * time.Hour
	// Whom a push service could contact about misuse. It must be an address, and Apple checks its
	// form. The page of the project says nothing about who runs this server.
	contact = "https://github.com/Heliopsy/vitalsink"
)

// ErrGone means that the browser no longer wants messages.
var ErrGone = errors.New("the browser has ended this subscription")

// Refused is an answer of the push service other than success. It holds only the status.
type Refused struct{ Status int }

func (r Refused) Error() string {
	return fmt.Sprintf("the push service answered with HTTP %d", r.Status)
}

// services are the hosts that browsers use. The address comes from a browser, so anything else
// could make the server call a machine in its own network.
var services = []string{
	"fcm.googleapis.com",         // Chrome, Edge on Android, Samsung Internet and most others
	".push.services.mozilla.com", // Firefox
	".push.apple.com",            // Safari
	".notify.windows.com",        // Edge on Windows
}

// Client sends the messages. Redirects are not followed, because they could lead to any host.
var Client = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Subscription is what a browser gives to whoever may send to it.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Key      []byte `json:"key"`  // public key of the browser
	Auth     []byte `json:"auth"` // shared secret
}

// NewSubscription checks what a browser sent. The keys are base64url, as browsers write them.
func NewSubscription(endpoint, key, auth string) (Subscription, error) {
	s := Subscription{Endpoint: endpoint}
	var err1, err2 error
	s.Key, err1 = base64.RawURLEncoding.DecodeString(strings.TrimRight(key, "="))
	s.Auth, err2 = base64.RawURLEncoding.DecodeString(strings.TrimRight(auth, "="))
	if err1 != nil || err2 != nil || len(s.Auth) != 16 {
		return Subscription{}, errors.New("this browser sent keys that cannot be used")
	}
	if _, err := ecdh.P256().NewPublicKey(s.Key); err != nil {
		return Subscription{}, errors.New("this browser sent keys that cannot be used")
	}
	if _, err := origin(endpoint); err != nil {
		return Subscription{}, err
	}
	return s, nil
}

// origin checks the address and returns the part that the proof of the sender names.
func origin(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || len(endpoint) > 2000 || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return "", errors.New("this browser sent an address that cannot be used")
	}
	host := strings.ToLower(u.Host)
	for _, s := range services {
		if host == s || strings.HasPrefix(s, ".") && strings.HasSuffix(host, s) {
			return "https://" + host, nil
		}
	}
	return "", errors.New("this browser uses a message service that vitalsink does not know")
}

// Key proves to push services who sends.
type Key struct{ private *ecdsa.PrivateKey }

// NewKey makes a key pair.
func NewKey() (Key, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return Key{k}, err
}

// Public is what a browser needs to subscribe.
func (k Key) Public() string {
	b, err := k.private.PublicKey.Bytes()
	if err != nil { // never for a key on this curve
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Message is what the service worker shows. Address is a page of this server.
type Message struct {
	Title   string `json:"title"`
	Text    string `json:"text"`
	Address string `json:"address"`
	Topic   string `json:"topic"` // a newer message with the same topic replaces the older one
}

// Send gives one message to the push service of the browser.
func (k Key) Send(ctx context.Context, s Subscription, m Message) error {
	audience, err := origin(s.Endpoint)
	if err != nil {
		return err
	}
	text, err := json.Marshal(m)
	if err != nil {
		return err
	}
	own, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	body, err := encrypt(text, s, own, salt)
	if err != nil {
		return err
	}
	proof, err := k.proof(audience, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("the address of the browser cannot be used")
	}
	topic := sha256.Sum256([]byte(m.Topic))
	for name, value := range map[string]string{
		"Authorization":    "vapid t=" + proof + ", k=" + k.Public(),
		"Content-Encoding": "aes128gcm", "Content-Type": "application/octet-stream",
		"TTL": fmt.Sprint(int(keepFor.Seconds())),
		// Up to 32 characters. The service may read this, so it gets no names.
		"Topic":      base64.RawURLEncoding.EncodeToString(topic[:24]),
		"User-Agent": "vitalsink",
	} {
		req.Header.Set(name, value)
	}
	res, err := Client.Do(req)
	if err != nil {
		// The error of the client holds the address, which is a secret.
		return errors.New("the push service cannot be reached")
	}
	_ = res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrGone
	case res.StatusCode < 200 || res.StatusCode > 299:
		return Refused{res.StatusCode}
	}
	return nil
}

// proof is the signed token of RFC 8292.
func (k Key) proof(audience string, now time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": now.Add(12 * time.Hour).Unix(), "sub": contact})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	text := enc.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + enc.EncodeToString(claims)
	h := sha256.Sum256([]byte(text))
	r, s, err := ecdsa.Sign(rand.Reader, k.private, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return text + "." + enc.EncodeToString(sig), nil
}

// encrypt makes the body of RFC 8291, so that only the browser can read it.
func encrypt(text []byte, s Subscription, own *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(text) > maxText {
		return nil, errors.New("the message is too long")
	}
	theirs, err := ecdh.P256().NewPublicKey(s.Key)
	if err != nil {
		return nil, err
	}
	shared, err := own.ECDH(theirs)
	if err != nil {
		return nil, err
	}
	public := own.PublicKey().Bytes()
	secret, err := hkdf.Key(sha256.New, shared, s.Auth, "WebPush: info\x00"+string(s.Key)+string(public), 32)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// Salt, size of a record, and our public key with its length. Then the only record, which
	// ends with 2 because it is the last one.
	head := append(bytes.Clone(salt), 0, 0, 16, 0, 65)
	head = append(head, public...)                                        // always 65 bytes on this curve
	return aead.Seal(head, nonce, append(bytes.Clone(text), 2), nil), nil //nolint:gosec // the nonce comes from a new key each time
}

// Box encrypts what is stored with AES-256-GCM. The tenant id is part of the check, so nothing
// opens for another tenant.
type Box struct{ aead cipher.AEAD }

// NewBox derives its key from the secret of the server for stored keys, 64 hexadecimal digits.
func NewBox(secret string) (Box, error) {
	b, err := hex.DecodeString(secret)
	if err != nil || len(b) != 32 {
		return Box{}, errors.New("VITALSINK_GARMIN_SECRET must be 64 hexadecimal digits, see: openssl rand -hex 32")
	}
	key, err := hkdf.Key(sha256.New, b, nil, "vitalsink push", 32)
	if err != nil {
		return Box{}, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return Box{}, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return Box{aead}, err
}

var errSealed = errors.New("what is stored for messages does not fit VITALSINK_GARMIN_SECRET")

func (b Box) seal(tenant string, text []byte) []byte {
	return b.aead.Seal(nil, nil, text, []byte(tenant)) //nolint:gosec // the cipher makes a random nonce itself
}

// SealKey and OpenKey store the key of a person.
func (b Box) SealKey(tenant string, k Key) ([]byte, error) {
	raw, err := k.private.Bytes()
	if err != nil {
		return nil, err
	}
	return b.seal(tenant, raw), nil
}

// OpenKey fails if the secret of the server has changed.
func (b Box) OpenKey(tenant string, sealed []byte) (Key, error) {
	raw, err := b.aead.Open(nil, nil, sealed, []byte(tenant))
	if err != nil {
		return Key{}, errSealed
	}
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return Key{}, errSealed
	}
	return Key{k}, nil
}

// SealSubscription and OpenSubscription store a browser.
func (b Box) SealSubscription(tenant string, s Subscription) ([]byte, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return b.seal(tenant, raw), nil
}

// OpenSubscription fails if the secret of the server has changed.
func (b Box) OpenSubscription(tenant string, sealed []byte) (s Subscription, err error) {
	raw, err := b.aead.Open(nil, nil, sealed, []byte(tenant))
	if err != nil || json.Unmarshal(raw, &s) != nil {
		return Subscription{}, errSealed
	}
	return s, nil
}
