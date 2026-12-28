package web

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/heliopsy/vitalsink/internal/config"
	"github.com/heliopsy/vitalsink/internal/imports"
)

func zipped(t *testing.T, files map[string]string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, content := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// upload sends a file as a browser does.
func (b *browser) upload(name, content string, header http.Header) answer {
	b.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	w, err := form.CreateFormFile("file", name)
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := io.WriteString(w, content); err != nil {
		b.t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		b.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, b.base+importPath, &body)
	if err != nil {
		b.t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	res, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	text, err := io.ReadAll(res.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return answer{res.StatusCode, res.Header, string(text)}
}

const takeoutWeight = "Takeout/Google Health/Physical Activity_GoogleData/Weight/weight.csv"

// spec: history-import/Upload a file
// spec: history-import/Nothing silently wrong
// spec: web-app/Bring in old data
func TestUploadOldData(t *testing.T) {
	t.Parallel()
	cfg := config.Config{ImportDir: t.TempDir()}
	s := newSite(t, cfg)
	inbox, err := imports.NewInbox(cfg.ImportDir, s.Ingester)
	if err != nil {
		t.Fatal(err)
	}
	anna, ben := s.as(t, "anna"), s.as(t, "ben")
	// Larger than any other form of the app.
	rows := "timestamp,weight grams,data source\n" + strings.Repeat("2026-03-10T07:00:00Z,71400,Example Scale\n", 5000)
	good := zipped(t, map[string]string{takeoutWeight: rows + "soon,71400,Example Scale\n", "Takeout/Google Health/Social/friends.csv": "a\nb\n",
		"noise.bin": noise(200 << 10)})

	if r := s.browser(t).upload("a.zip", good, nil); r.Status != http.StatusSeeOther || r.Header.Get("Location") != "/login" {
		t.Errorf("signed out: %d", r.Status)
	}
	if r := anna.upload("a.zip", good, http.Header{"Origin": {"https://evil.example"}, "Sec-Fetch-Site": {"cross-site"}}); r.Status != http.StatusForbidden {
		t.Errorf("from another site: %d", r.Status)
	}
	for name, c := range map[string]struct{ file, content, want string }{
		"nothing": {"", "", "Choose a file first."},
		"text":    {"a.zip", "hello", "This is not a complete ZIP file."},
		"other":   {"a.zip", zipped(t, map[string]string{"a.txt": "x"}), "does not look like one of the exports"},
		"outside": {"a.zip", zipped(t, map[string]string{"../" + takeoutWeight: rows}), "point outside of it"},
	} {
		if r := anna.upload(c.file, c.content, nil); r.Status != http.StatusUnprocessableEntity || !strings.Contains(r.Body, c.want) {
			t.Errorf("%s: %d", name, r.Status)
		}
	}
	if r := anna.post(importPath, nil); r.Status != http.StatusUnprocessableEntity {
		t.Errorf("no upload form: %d", r.Status)
	}
	if len(s.Engine.started) != 0 {
		t.Error("a refused file started the job")
	}

	if r := anna.upload("a.zip", good, nil); r.Status != http.StatusSeeOther || r.Header.Get("Location") != importPath+"?done=sent" {
		t.Fatalf("upload: %d %s", r.Status, r.Body)
	}
	if !slices.Equal(s.Engine.started, []string{imports.JobName}) {
		t.Errorf("started %v", s.Engine.started)
	}
	page := anna.get(importPath + "?done=sent").Body
	contains(t, page, "The file is here.", "Waiting to be read.", `data-watch="/devices/import"`, `data-arrival="reading-0-0"`, "Your last file is still being read")
	if strings.Contains(page, `type="file"`) {
		t.Error("offers a second upload")
	}
	if r := anna.upload("a.zip", good, nil); r.Status != http.StatusConflict {
		t.Errorf("second file: %d", r.Status)
	}
	if err := inbox.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	page = anna.get(importPath).Body
	contains(t, page, "Read. 1 value, all of them new.", `data-arrival="arrived"`, "Google Takeout, 2", "weight (time not clear)", "Social (personal, not health data)", "Kept, but not shown yet", `type="file"`)
	contains(t, anna.get(historyPath).Body, "Google Takeout file")
	contains(t, anna.get("/devices").Body, "Google Takeout file")

	if r := anna.upload("a.zip", good, nil); r.Status != http.StatusSeeOther {
		t.Fatalf("again: %d", r.Status)
	}
	if err := inbox.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	contains(t, anna.get(importPath).Body, "nothing was added", "Earlier files (1)")
	if strings.Contains(ben.get(importPath).Body, "Google Takeout, 2") {
		t.Error("ben sees the file of anna")
	}
}

// noise does not get smaller in a ZIP file.
func noise(n int) string {
	b, x := make([]byte, n), uint32(1)
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	return string(b)
}

// spec: web-app/Bring in old data
func TestPageForOldData(t *testing.T) {
	t.Parallel()
	s := newSite(t, config.Config{Adapters: everyWay.Adapters, GarminSecret: everyWay.GarminSecret, ImportDir: t.TempDir()})
	b := s.as(t, "anna")
	page := b.get(importPath).Body
	for _, o := range oldSources {
		contains(t, page, `href="#`+o.Slug+`"`, `<section class="source" id="`+o.Slug+`"`)
		_, section, _ := strings.Cut(page, `<section class="source" id="`+o.Slug+`"`)
		section, _, _ = strings.Cut(section, "</section>")
		if got := strings.Contains(section, `type="file"`); got != (o.Format != "") {
			t.Errorf("%s: takes a file: %t", o.Slug, got)
		}
		if o.Format != "" && imports.Title(o.Format) == "" {
			t.Errorf("%s: no reader", o.Slug)
		}
		if o.Takes == "" || len(o.Steps) == 0 || len(o.Arrives) == 0 || len(o.Missing) == 0 || (o.Expires == "") != o.Live {
			t.Errorf("%s: something is missing", o.Slug)
		}
		for _, slug := range o.Things {
			if !slices.ContainsFunc(things, func(th thing) bool { return th.Slug == slug }) {
				t.Errorf("%s: no thing %s", o.Slug, slug)
			}
		}
	}
	// Every address on the page exists, and every part of it.
	for _, m := range regexp.MustCompile(`href="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		link := m[1]
		if strings.HasPrefix(link, "https://") {
			continue // opened by hand, see docs/backfill.md
		}
		path, part, _ := strings.Cut(link, "#")
		body := page
		if path != "" {
			r := b.get(path)
			if body = r.Body; r.Status != http.StatusOK {
				t.Errorf("%s: %d", link, r.Status)
			}
		}
		if part != "" && !strings.Contains(body, `id="`+part+`"`) {
			t.Errorf("%s leads nowhere", link)
		}
	}
	for _, f := range imports.Formats {
		if !slices.ContainsFunc(oldSources, func(o oldSource) bool { return o.Format == f.Name }) {
			t.Errorf("no steps for %s", f.Name)
		}
	}
	contains(t, page, "cannot read <code>Health Connect.zip</code> itself")
	// People find it from everywhere.
	contains(t, b.get("/").Body, `href="/devices/import"`)
	contains(t, b.get("/devices").Body, `href="/devices/import"`)
	contains(t, b.get("/devices/connect").Body, `href="/devices/import"`)
	contains(t, b.get("/devices/connect/fitbit/android").Body, `href="/devices/import#google-health"`)
	if strings.Contains(b.get("/devices/connect/garmin/key").Body, `href="/devices/import#`) {
		t.Error("the key of Garmin needs no file")
	}

	off := newSite(t, config.Config{}).as(t, "anna")
	page = off.get(importPath).Body
	contains(t, page, "This server takes no files yet", "VITALSINK_IMPORT_DIR")
	if strings.Contains(page, `type="file"`) {
		t.Error("offers an upload that is turned off")
	}
}

func TestNamesOfTypes(t *testing.T) {
	got := typeCounts(map[string]int{"com.samsung.shealth.food_info": 1200, "HKCategoryTypeIdentifierMindfulSession": 2})
	if want := []typeCount{{"Mindful Session", number(2, 0)}, {"food info", number(1200, 0)}}; !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

func TestImportInWords(t *testing.T) {
	v := visitor{TimeZone: "UTC"}
	for _, c := range []struct {
		i           imports.Import
		state, text string
	}{
		{imports.Import{Status: "running", Result: imports.Result{Found: 1200}}, "reading", "values so far"},
		{imports.Import{Status: "done", Result: imports.Result{Found: 5, New: 2, Parts: 1}}, "done", "5 values, 2 of them new"},
		{imports.Import{Status: "done", Result: imports.Result{Parts: 1}}, "partly", "nothing in it"},
		{imports.Import{Status: "failed", Problem: imports.ErrDamaged.Error(), Result: imports.Result{Parts: 3, Found: 5, New: 5}}, "partly", "all of them new"},
		{imports.Import{Status: "failed", Problem: imports.ErrLost.Error()}, "failed", "The server lost the file"},
	} {
		if s := v.shownImport(c.i); s.State != c.state || !strings.Contains(s.Lead, c.text) {
			t.Errorf("got %s, %q, want %s, %q", s.State, s.Lead, c.state, c.text)
		}
	}
}
