package upload

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/thereisnotime/vitalsink/internal/identity"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

func gzipped(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := z.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// spec: android-ingest/Size limits
func TestReadBodyStopsAtTheLimit(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		encoding string
		body     []byte
		want     string
		err      error
	}{
		"plain":            {"", []byte("hello"), "hello", nil},
		"gzip":             {"gzip", gzipped(t, "hello"), "hello", nil},
		"exactly at limit": {"gzip", gzipped(t, strings.Repeat("a", 100)), strings.Repeat("a", 100), nil},
		"plain too large":  {"", bytes.Repeat([]byte("a"), 101), "", ErrTooLarge},
		"small but bursts": {"gzip", gzipped(t, strings.Repeat("a", 10000)), "", ErrTooLarge},
		"not gzip":         {"gzip", []byte("hello"), "", ErrBody},
		"unknown encoding": {"br", []byte("hello"), "", ErrBody},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", bytes.NewReader(c.body))
		r.Header.Set("Content-Encoding", c.encoding)
		got, err := ReadBody(httptest.NewRecorder(), r, 100)
		if string(got) != c.want || !errors.Is(err, c.err) {
			t.Errorf("%s: got %d bytes, %v", name, len(got), err)
		}
	}
}

// spec: android-ingest/Safe retries
func TestOnceRepeatsTheFirstAnswer(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	admin, app := testdb.Pool(t, d.AdminURL), testdb.Pool(t, d.AppURL)
	if err := identity.CreateTenant(t.Context(), admin, "anna", "UTC"); err != nil {
		t.Fatal(err)
	}
	pair := func() (string, identity.Principal) {
		code, err := identity.CreateCode(t.Context(), admin, "anna", "generic", "phone")
		if err != nil {
			t.Fatal(err)
		}
		token, p, err := identity.Redeem(t.Context(), app, "generic", code)
		if err != nil {
			t.Fatal(err)
		}
		return token, p
	}
	token, first := pair()
	_, second := pair()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	if _, err := Authenticate(r, app, "generic"); !errors.Is(err, identity.ErrRejected) {
		t.Errorf("no token: got %v", err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	if p, err := Authenticate(r, app, "generic"); err != nil || p != first {
		t.Errorf("good token: got %v, %v", p, err)
	}
	if _, err := Authenticate(r, app, "health-bridge"); !errors.Is(err, identity.ErrRejected) {
		t.Errorf("token of another adapter: got %v", err)
	}

	calls := 0
	var fault error
	send := func(p identity.Principal, key, body string) (Answer, error) {
		return Once(t.Context(), app, p, key, []byte(body), func(context.Context) (Answer, error) {
			calls++
			return Answer{Status: 200, Body: []byte(strconv.Itoa(calls))}, fault
		})
	}
	fault = errors.New("database gone")
	if _, err := send(first, "k", "body"); !errors.Is(err, fault) {
		t.Fatalf("fault: got %v", err)
	}
	fault = nil
	for range 2 { // the fault was not stored, the success is
		if a, err := send(first, "k", "body"); err != nil || a.Status != 200 || string(a.Body) != "2" {
			t.Fatalf("got %v, %v", a, err)
		}
	}
	if _, err := send(first, "k", "other"); !errors.Is(err, ErrKeyReused) {
		t.Errorf("other body: got %v", err)
	}
	if a, err := send(second, "k", "other"); err != nil || string(a.Body) != "3" {
		t.Errorf("another device may use the same key: got %v, %v", a, err)
	}
}
