package export

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/demo"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/summary"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// spec: tenancy/Tenant administration
func TestExportHoldsEverythingOfOneTenant(t *testing.T) {
	d := testdb.New(t)
	app, admin := testdb.Pool(t, d.AppURL), testdb.Pool(t, d.AdminURL)
	in := &ingest.Ingester{Pool: app, Parsers: adapters.Parsers}
	messages, err := demo.Messages(time.Now().Add(-24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for i, name := range []string{"anna", "ben"} {
		if err := identity.CreateTenant(t.Context(), admin, name, "UTC"); err != nil {
			t.Fatal(err)
		}
		code, err := identity.CreateCode(t.Context(), admin, name, "generic", name+"'s phone")
		if err != nil {
			t.Fatal(err)
		}
		token, p, err := identity.Redeem(t.Context(), app, "generic", code)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = token
		for _, m := range messages[:6+i] {
			if _, err := in.Receive(t.Context(), p.TenantID, ingest.Message{
				Adapter: "generic", DeviceID: p.DeviceID, Body: m.Body,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := summary.Rebuild(t.Context(), app); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := Write(t.Context(), admin, "anna", &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	lines, sum, original := 0, 0, ""
	s := bufio.NewScanner(&out)
	s.Buffer(nil, 64<<20)
	for s.Scan() {
		if strings.Contains(s.Text(), "ben's") || strings.Contains(s.Text(), tokens["anna"]) || strings.Contains(s.Text(), "token_hash") {
			t.Errorf("a line of kind %.20s holds what it must not", s.Text())
		}
		var l struct {
			Kind string
			Data struct {
				Lines int
				Body  string `json:"body_base64"`
			}
		}
		if err := json.Unmarshal(s.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		if l.Kind == "original" && original == "" {
			original = l.Data.Body
		}
		if l.Kind == "end" {
			sum = l.Data.Lines
			continue
		}
		got[l.Kind]++
		lines++
	}
	if s.Err() != nil || sum != lines {
		t.Errorf("%d lines, the end says %d, %v", lines, sum, s.Err())
	}
	if b, err := base64.StdEncoding.DecodeString(original); err != nil || !bytes.Equal(b, messages[0].Body) {
		t.Errorf("the first original differs, %v", err)
	}
	for kind, table := range map[string]string{
		"device": "credential", "source": "source", "original": "raw_message", "reading": "reading",
		"session": "session", "stage": "session_stage", "summary": "summary",
	} {
		var want int
		if err := admin.QueryRow(t.Context(), "SELECT count(*) FROM "+table+" WHERE tenant_id = (SELECT id FROM tenant WHERE name = 'anna')").Scan(&want); err != nil {
			t.Fatal(err)
		}
		if got[kind] != want || want == 0 {
			t.Errorf("%s: %d lines, %d rows", kind, got[kind], want)
		}
	}
	if err := Write(t.Context(), admin, "nobody", &out); err == nil {
		t.Error("an unknown name must fail")
	}
}

// spec: web-app/Download your data
func TestTextIsNoFormula(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "Pixel 9": "Pixel 9", "a=b": "a=b", "=1+1": "'=1+1", "+1": "'+1", "-1": "'-1", "@SUM(A1)": "'@SUM(A1)",
		" \t\r\n=1": "'=1", "\u00a0=1": "'=1", "x;=1": "x =1", "x\n=1": "x =1", "＝1": "'＝1", "\x00=1": "'=1",
	} {
		if got := text(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
