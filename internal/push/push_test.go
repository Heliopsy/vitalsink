package push

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The browser in the example of RFC 8291, appendix A. The values are public.
var example = [2]string{
	"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4",
	"BTBZMqHH6r4Tts7J_aSIgg",
}

func decode(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291, appendix A.
//
// spec: alerts/Delivery to browsers
func TestEncryptionOfTheStandard(t *testing.T) {
	t.Parallel()
	own, err := ecdh.P256().NewPrivateKey(decode(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSubscription("https://fcm.googleapis.com/fcm/send/x", example[0], example[1])
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt([]byte("When I grow up, I want to be a watermelon"), s, own, decode(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	const want = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_" +
		"yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if enc := base64.RawURLEncoding.EncodeToString(got); enc != want {
		t.Errorf("got  %s\nwant %s", enc, want)
	}
	if _, err := encrypt(make([]byte, maxText+1), s, own, make([]byte, 16)); err == nil {
		t.Error("a message that no service takes")
	}
}

// spec: alerts/Delivery to browsers
func TestOnlyKnownServices(t *testing.T) {
	t.Parallel()
	key, auth := example[0], example[1]
	for _, e := range []string{"https://fcm.googleapis.com/fcm/send/a", "https://updates.push.services.mozilla.com/wpush/v2/a",
		"https://web.push.apple.com/a", "https://wns2-par02p.notify.windows.com/w/?token=a"} {
		if _, err := NewSubscription(e, key, auth); err != nil {
			t.Errorf("%s: %v", e, err)
		}
	}
	for _, e := range []string{"", "http://fcm.googleapis.com/a", "https://127.0.0.1/a", "https://example.org/a", "https://fcm.googleapis.com:8443/a",
		"https://fcm.googleapis.com@127.0.0.1/a", "https://fcm.googleapis.com.example.org/a", "https://xpush.apple.com/a", "https://evilfcm.googleapis.com/a",
		"https://fcm.googleapis.com/" + strings.Repeat("a", 2000), "file:///etc/passwd", "https://a@fcm.googleapis.com/a"} {
		if _, err := NewSubscription(e, key, auth); err == nil {
			t.Errorf("%.60s is accepted", e)
		}
	}
	for _, k := range [][2]string{{"", auth}, {key, ""}, {key[:40], auth}, {strings.Repeat("A", 87), auth}, {"?", "?"}} {
		if _, err := NewSubscription("https://fcm.googleapis.com/a", k[0], k[1]); err == nil {
			t.Errorf("keys %v are accepted", k)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// spec: alerts/Delivery to browsers
func TestSend(t *testing.T) { // not parallel, because it replaces the transport
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSubscription("https://web.push.apple.com/secret-address", example[0], example[1])
	if err != nil {
		t.Fatal(err)
	}
	status, calls := http.StatusCreated, 0
	var failure error
	Client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if failure != nil {
			return nil, failure
		}
		body, _ := io.ReadAll(r.Body)
		if r.URL.String() != s.Endpoint || r.Header.Get("TTL") != "86400" || r.Header.Get("Content-Encoding") != "aes128gcm" || len(r.Header.Get("Topic")) != 32 {
			t.Errorf("request %s %v", r.URL, r.Header)
		}
		if strings.Contains(string(body), "Watch") {
			t.Error("the text is readable")
		}
		token, public, _ := strings.Cut(strings.TrimPrefix(r.Header.Get("Authorization"), "vapid t="), ", k=")
		parts := strings.Split(token, ".")
		if public != k.Public() || len(parts) != 3 {
			t.Fatalf("proof %s", r.Header.Get("Authorization"))
		}
		sig, h := decode(t, parts[2]), sha256.Sum256([]byte(parts[0]+"."+parts[1]))
		if len(sig) != 64 || !ecdsa.Verify(&k.private.PublicKey, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			t.Error("the signature is wrong")
		}
		var c struct {
			Aud, Sub string
			Exp      int64
		}
		if err := json.Unmarshal(decode(t, parts[1]), &c); err != nil || c.Aud != "https://web.push.apple.com" || c.Sub != contact ||
			time.Until(time.Unix(c.Exp, 0)) > 24*time.Hour {
			t.Errorf("claims %+v, %v", c, err)
		}
		return &http.Response{StatusCode: status, Body: http.NoBody, Header: http.Header{"Location": {"https://127.0.0.1/"}}, Request: r}, nil
	})
	t.Cleanup(func() { Client.Transport = nil })
	send := func() error { return k.Send(t.Context(), s, Message{Title: "Watch", Topic: "device:1"}) }
	if err := send(); err != nil {
		t.Error(err)
	}
	for _, status = range []int{404, 410} {
		if err := send(); !errors.Is(err, ErrGone) {
			t.Errorf("%d: %v", status, err)
		}
	}
	calls = 0
	for _, status = range []int{307, 403, 429, 500} {
		if err := send(); !errors.Is(err, Refused{status}) {
			t.Errorf("%d: %v", status, err)
		}
	}
	if calls != 4 {
		t.Errorf("%d requests, a redirect was followed", calls)
	}
	failure = errors.New("dial")
	if err := send(); err == nil || strings.Contains(err.Error(), "secret-address") {
		t.Errorf("the address is in the error: %v", err)
	}
}

// spec: alerts/Delivery to browsers
func TestSealed(t *testing.T) {
	t.Parallel()
	a, err := NewBox(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewBox(strings.Repeat("cd", 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewBox("short"); err == nil {
		t.Error("a short secret")
	}
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := a.SealKey("anna", k)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.OpenKey("anna", sealed); err != nil || got.Public() != k.Public() {
		t.Errorf("open: %v", err)
	}
	if _, err := a.OpenKey("ben", sealed); err == nil {
		t.Error("opens for another person")
	}
	if _, err := b.OpenKey("anna", sealed); err == nil {
		t.Error("opens with another secret")
	}
	if sealed, err = a.SealSubscription("anna", Subscription{Endpoint: "https://x"}); err != nil || strings.Contains(string(sealed), "https") {
		t.Errorf("sealed: %v", err)
	}
	if s, err := a.OpenSubscription("anna", sealed); err != nil || s.Endpoint != "https://x" {
		t.Errorf("open: %v", err)
	}
	if _, err := a.OpenSubscription("ben", sealed); err == nil {
		t.Error("opens for another person")
	}
}
