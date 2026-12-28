package web

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/demo"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/summary"
)

func (s *site) device(t *testing.T, person, label string) string {
	t.Helper()
	var id string
	err := s.Admin.QueryRow(t.Context(), `INSERT INTO credential (tenant_id, adapter, label, token_hash)
		VALUES ($1, 'generic', $2::text, sha256($2::text::bytea)) RETURNING id::text`, tenantID(t, s, person), label).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// sizes returns what the devices page is made from.
func (s *site) sizes(t *testing.T, person string) (held []holding, e values) {
	t.Helper()
	v := visitor{TenantID: tenantID(t, s, person)}
	err := db.InTenant(t.Context(), s.App, v.TenantID, func(tx pgx.Tx) (err error) {
		if held, err = holdings(t.Context(), tx, v); err != nil {
			return err
		}
		e, err = estimate(t.Context(), tx, v)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return held, e
}

// spec: web-app/Size of the data
func TestSizeOfMessages(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	s.Ingester.Parsers["generic"] = ingest.Parser{Version: "1", Parse: func(m ingest.Message) (ingest.Batch, error) {
		if m.Kind == "bad" {
			return ingest.Batch{}, ingest.ErrUnparseable
		}
		return ingest.Batch{}, nil
	}}
	send := func(person, device, adapter, kind, body string) {
		t.Helper()
		_, err := s.Ingester.Receive(t.Context(), tenantID(t, s, person), ingest.Message{Adapter: adapter, Kind: kind, DeviceID: device, Body: []byte(body)})
		if (err != nil) != (kind == "bad") {
			t.Fatal(err)
		}
	}
	anna := s.as(t, "anna")
	if strings.Contains(anna.get("/devices").Body, "Nothing is stored yet") {
		t.Error("a total without any connection")
	}
	phone, blocked := s.device(t, "anna", "phone"), s.device(t, "anna", "old scale")
	contains(t, anna.get("/devices").Body, "Nothing is stored yet.")

	send("anna", phone, "generic", "good", strings.Repeat("a", 500000)) // compresses to about 2 KB
	send("anna", phone, "generic", "bad", "short")
	send("anna", blocked, "generic", "good", "waits to be parsed")
	send("anna", "", "garmin", "bad", "{")
	send("ben", s.device(t, "ben", "bens phone"), "generic", "good", strings.Repeat("b", 5000000))
	s.exec(t, "UPDATE credential SET revoked_at = now() WHERE id = $1", blocked)
	s.want(t, "0", "SELECT count(*) FROM raw_message WHERE stored_size IS DISTINCT FROM pg_column_size(body)")
	if err := db.InTenant(t.Context(), s.App, tenantID(t, s, "anna"), func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO raw_message (tenant_id, adapter, kind, credential_id, body, sha256)
			VALUES (current_tenant(), 'generic', 'good', $1, 'waits', sha256('waits'))`, blocked)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	held, _ := s.sizes(t, "anna")
	if len(held) != 3 {
		t.Errorf("got %d holdings", len(held))
	}
	var total int64
	for _, h := range held {
		total += h.bytes
		s.want(t, number(float64(h.bytes), 0), "SELECT to_char(sum(pg_column_size(body)), 'FM999,999') FROM raw_message WHERE tenant_id = $1 AND coalesce(credential_id::text, '') = $2",
			tenantID(t, s, "anna"), h.device)
	}
	page := anna.get("/devices").Body
	contains(t, page, "All your data takes about ", size(total)+" of it are the original messages", "Script or tool, blocked",
		"Garmin Connect</strong><span class=\"hint\">not connected")
	if n := strings.Count(page, "stored: "); n != 3 {
		t.Errorf("%d connections have a size, want 3\n%s", n, page)
	}
	if r := anna.follow(anna.post("/devices/revoke", url.Values{"device": {phone}}), "/devices?done=revoked", nil); !strings.Contains(r.Body, size(total)+" of it are the original messages") {
		t.Error("blocking a device changed the total")
	}
}

// The estimate has fixed sizes per row, so a new index or column can make it wrong.
// spec: web-app/Size of the data
func TestEstimate(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{})
	messages, err := demo.Messages(time.Now().AddDate(0, 0, -1))
	if err != nil {
		t.Fatal(err)
	}
	tables := func() (bytes int64) {
		t.Helper()
		err := s.Admin.QueryRow(t.Context(), `SELECT sum(pg_total_relation_size(coalesce(i.inhrelid, c.oid))) FROM pg_class c LEFT JOIN pg_inherits i ON i.inhparent = c.oid
			WHERE c.oid = ANY ('{raw_message,reading,summary,session,session_stage}'::regclass[])`).Scan(&bytes)
		if err != nil {
			t.Fatal(err)
		}
		return bytes
	}
	fill := func(person string, messages []demo.Message) {
		t.Helper()
		devices := map[string]string{demo.Watch: s.device(t, person, person+" watch"), demo.Phone: s.device(t, person, person+" phone")}
		for _, m := range messages {
			_, err := s.Ingester.Receive(t.Context(), tenantID(t, s, person), ingest.Message{Adapter: "generic", Kind: "upload", DeviceID: devices[m.Source], Body: m.Body})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	near := func(what string, got, want int64) {
		t.Helper()
		if off := float64(got)/float64(want) - 1; off < -.33 || off > .33 {
			t.Errorf("%s: estimated %d, but it is %d (%.0f%%)", what, got, want, 100*off)
		}
	}
	whole := func(person string) (bytes int64) {
		t.Helper()
		held, e := s.sizes(t, person)
		if !e.known {
			t.Fatalf("no estimate for %s", person)
		}
		for _, h := range held {
			bytes += h.bytes + h.messages*perMessage
		}
		return bytes + e.byAdapter["generic"]
	}

	empty := tables()
	fill("anna", messages)
	if _, e := s.sizes(t, "anna"); e.known {
		t.Error("an estimate before the summaries are there")
	}
	contains(t, s.as(t, "anna").get("/devices").Body, "The original messages take", "KB of messages<", "cannot be said right now")
	if err := summary.Rebuild(t.Context(), s.App); err != nil {
		t.Fatal(err)
	}
	near("one person", whole("anna"), tables()-empty)

	before, anna := tables(), whole("anna")
	fill("ben", messages[len(messages)-30:])
	if err := summary.Rebuild(t.Context(), s.App); err != nil {
		t.Fatal(err)
	}
	near("a small second person", whole("ben"), tables()-before)
	if again := whole("anna"); again != anna {
		t.Errorf("the data of ben changed the estimate for anna from %d to %d", anna, again)
	}

	// Two devices of one kind share the values by what each has sent.
	p := devicesPage{}
	err = db.InTenant(t.Context(), s.App, tenantID(t, s, "anna"), func(tx pgx.Tx) (err error) {
		p.Active, err = devices(t.Context(), tx, visitor{TenantID: tenantID(t, s, "anna")}, time.Now())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	held, e := s.sizes(t, "anna")
	p.addSizes(held, e, visitor{})
	for _, d := range p.Active {
		want := `^about [1-3]\.\d MB$` // it sent 7% of the values
		if strings.HasSuffix(d.Label, "watch") {
			want = `^about [23]\d MB$`
		}
		if !regexp.MustCompile(want).MatchString(d.Size) {
			t.Errorf("%s: %s", d.Label, d.Size)
		}
	}
	// Without the originals nobody knows any more who sent what.
	e.expire = true
	p.addSizes(held, e, visitor{})
	for _, d := range p.Active {
		if !strings.HasSuffix(d.Size, " of messages") {
			t.Errorf("%s: %s", d.Label, d.Size)
		}
	}
	// A metric without daily summaries would hide its readings.
	s.exec(t, "INSERT INTO metric_setting (tenant_id, metric_id, daily) SELECT $1, id, false FROM metric LIMIT 1", tenantID(t, s, "anna"))
	if _, e := s.sizes(t, "anna"); e.known {
		t.Error("an estimate without all summaries")
	}
}

// spec: web-app/Size of the data
func TestSizeInWords(t *testing.T) {
	for bytes, want := range map[int64]string{0: "nothing yet", 1: "less than 1 KB", 999: "less than 1 KB", 1000: "1.0 KB", 640400: "640 KB", 999499: "999 KB",
		999500: "1.0 MB", 9949999: "9.9 MB", 9950000: "10 MB", 12440000: "12 MB", 999500000: "1.0 GB", 1234567000000: "1,235 GB"} {
		if got := size(bytes); got != want {
			t.Errorf("%d: got %q, want %q", bytes, got, want)
		}
	}
	for bytes, want := range map[int64]string{0: "nothing yet", 5: "less than 1 KB", 1000: "about 1.0 KB", 832025: "about 830 KB", 484679000: "about 480 MB", 1234567000: "about 1.2 GB", 996000000: "about 1.0 GB"} {
		if got := about(bytes); got != want {
			t.Errorf("about %d: got %q, want %q", bytes, got, want)
		}
	}
}
