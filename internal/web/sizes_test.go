package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/ingest"
)

// spec: web-app/Size of the data
func TestSizePerConnection(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.Ingester.Parsers["sized"] = ingest.Parser{Version: "1", Parse: func(m ingest.Message) (ingest.Batch, error) {
		if m.Kind == "bad" {
			return ingest.Batch{}, ingest.ErrUnparseable
		}
		return ingest.Batch{}, nil
	}}
	device := func(person, label string) string {
		t.Helper()
		var id string
		err := s.Admin.QueryRow(t.Context(), `INSERT INTO credential (tenant_id, adapter, label, token_hash)
			VALUES ($1, 'generic', $2::text, sha256($2::text::bytea)) RETURNING id::text`, tenantID(t, s, person), label).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	send := func(person, device, adapter, kind, body string) {
		t.Helper()
		_, err := s.Ingester.Receive(t.Context(), tenantID(t, s, person), ingest.Message{Adapter: adapter, Kind: kind, DeviceID: device, Body: []byte(body)})
		if (err != nil) != (kind == "bad" || adapter == "off") {
			t.Fatal(err)
		}
	}
	anna := s.as(t, "anna")
	if strings.Contains(anna.get("/devices").Body, "Stored in total") {
		t.Error("a total without any connection")
	}
	phone, blocked, silent := device("anna", "phone"), device("anna", "old scale"), device("anna", "silent")
	contains(t, anna.get("/devices").Body, "Stored in total: nothing yet.")

	send("anna", phone, "sized", "good", strings.Repeat("a", 500000)) // compresses to about 2 KB
	send("anna", phone, "sized", "bad", "short")
	send("anna", blocked, "off", "good", "waits for its parser")
	send("anna", "", "garmin", "bad", "{")
	send("ben", device("ben", "bens phone"), "sized", "good", strings.Repeat("b", 5000000))
	s.exec(t, "UPDATE credential SET revoked_at = now() WHERE id = $1", blocked)
	s.want(t, "1", "SELECT count(*) FROM raw_message WHERE stored_size IS NULL")
	s.want(t, "0", "SELECT count(*) FROM raw_message WHERE stored_size <> pg_column_size(body)")

	var got []holding
	err := db.InTenant(t.Context(), s.App, tenantID(t, s, "anna"), func(tx pgx.Tx) (err error) {
		got, err = holdings(t.Context(), tx, visitor{TenantID: tenantID(t, s, "anna")})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sizes, total := map[string]int64{}, int64(0)
	for _, h := range got {
		sizes[h.device+h.adapter] += h.bytes
		total += h.bytes
	}
	for key, where := range map[string]string{phone + "sized": "credential_id = '" + phone + "'", blocked + "off": "credential_id = '" + blocked + "'", "garmin": "credential_id IS NULL"} {
		s.want(t, number(float64(sizes[key]), 0), "SELECT to_char(sum(pg_column_size(body)), 'FM999,999') FROM raw_message WHERE "+where)
	}
	if len(got) != 3 || sizes[silent+"sized"] != 0 {
		t.Errorf("got %d holdings", len(got))
	}
	page := anna.get("/devices").Body
	contains(t, page, "Stored in total: "+size(total)+".", ">stored: "+size(sizes[phone+"sized"])+"<", "Script or tool, blocked",
		"Garmin Connect</strong><span class=\"hint\">not connected", "less than 1 KB", "are not counted")
	if r := anna.follow(anna.post("/devices/revoke", url.Values{"device": {phone}}), "/devices?done=revoked", nil); !strings.Contains(r.Body, "Stored in total: "+size(total)+".") {
		t.Error("blocking a device changed the total")
	}
}

// spec: web-app/Size of the data
func TestSizeInWords(t *testing.T) {
	for bytes, want := range map[int64]string{0: "nothing yet", 1: "less than 1 KB", 999: "less than 1 KB", 1000: "1 KB", 640400: "640 KB", 999499: "999 KB",
		999500: "1.0 MB", 12440000: "12.4 MB", 999949999: "999.9 MB", 999950000: "1.0 GB", 1234567000000: "1,234.6 GB"} {
		if got := size(bytes); got != want {
			t.Errorf("%d: got %q, want %q", bytes, got, want)
		}
	}
}
