package web

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/imports"
)

const (
	// Uploads can fill the disk, so only a few run at a time.
	maxUploads   = 2
	importsShown = 5
)

// oldRoutes adds the page that brings in old data.
func (a *app) oldRoutes() {
	a.page("GET "+importPath, func(w http.ResponseWriter, r *http.Request, v visitor) error {
		return a.oldPage(w, r, v, http.StatusOK, "")
	})
	if a.inbox != nil {
		// The form fields around the file take a little too.
		a.pageUpTo(imports.MaxUpload+maxForm, "POST "+importPath, a.upload)
	}
}

// shownImport is one file in words.
type shownImport struct {
	Title, When, Size string
	State             string // reading, done, partly or failed
	Lead              string
	Notes             []string
	Kept, Left        []typeCount // not shown, and not stored
	Progress          string      // changes whenever the page should show something new
}

type typeCount struct {
	Name  string
	Count string
}

type oldPage struct {
	Off     bool // this server takes no uploads
	Current *shownImport
	Past    []shownImport
	Sources []oldSource
	// Reminders are the formats of which there is a file already.
	Reminders []fileReminder
}

func (a *app) oldPage(w http.ResponseWriter, r *http.Request, v visitor, status int, problem string) error {
	p := oldPage{Off: a.inbox == nil, Sources: oldSources}
	err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
		p.Reminders, err = fileReminders(r.Context(), tx)
		return err
	})
	if err != nil {
		return err
	}
	if a.inbox != nil {
		var all []imports.Import
		err := a.in(r.Context(), v, func(tx pgx.Tx) error {
			var err error
			all, err = a.inbox.List(r.Context(), tx, v.TenantID, importsShown)
			return err
		})
		if err != nil {
			return err
		}
		for i, one := range all {
			if s := v.shownImport(one); i == 0 {
				p.Current = &s
			} else {
				p.Past = append(p.Past, s)
			}
		}
	}
	return a.render(w, status, view{Title: "Bring in old data", Page: "import", Visitor: &v,
		Notice: map[string]string{"sent": "The file is here. You can close this page, it is read in the background.", "reminders": "Saved."}[r.URL.Query().Get("done")],
		Error:  problem, Data: p})
}

func (v visitor) shownImport(i imports.Import) shownImport {
	s := shownImport{Title: cmp.Or(imports.Title(i.Format), i.Format), When: v.clock(&i.Created), Size: size(i.Size)}
	r := i.Result
	values := counted(r.Found, "value", "values")
	switch {
	case i.Open():
		s.State, s.Progress = "reading", fmt.Sprintf("reading-%d-%d", r.Parts, r.Found)
		s.Lead = "Waiting to be read. This starts within 5 minutes and mostly at once."
		if i.Status == "running" {
			s.Lead = "Being read. " + values + " so far."
		}
		return s
	case i.Status == "failed" && r.Parts == 0:
		s.State, s.Progress = "failed", "none"
		s.Lead = sentence(i.Problem)
		return s
	case i.Status == "failed":
		s.State, s.Progress = "partly", "none"
		s.Notes = append(s.Notes, sentence(i.Problem))
	default:
		s.State, s.Progress = "done", "arrived"
	}
	switch {
	case r.Found == 0:
		s.State, s.Progress, s.Lead = "partly", "none", "There was nothing in it that vitalsink can show."
	case r.New == 0:
		s.Lead = "Read. All " + values + " were already here, so nothing was added."
	case r.New == r.Found:
		s.Lead = "Read. " + values + ", all of them new."
	default:
		s.Lead = "Read. " + values + ", " + number(float64(r.New), 0) + " of them new."
	}
	if r.New > 0 {
		s.Notes = append(s.Notes, "The charts are drawn again now. With many years, this can take a while.")
	}
	if r.Rejected > 0 {
		s.Notes = append(s.Notes, counted(r.Rejected, "value was", "values were")+" impossible, such as a time in the future, and left out.")
	}
	if r.Expired > 0 {
		s.Notes = append(s.Notes, counted(r.Expired, "value is", "values are")+" from days that this server has cleaned up, and left out.")
	}
	if r.FailedParts > 0 {
		s.Notes = append(s.Notes, counted(r.FailedParts, "part", "parts")+" of the file could not be read. The original is kept.")
	}
	s.Kept, s.Left = typeCounts(r.Kept), typeCounts(r.LeftOut)
	return s
}

// typeCounts puts the names of types into words, as far as that works without a list.
func typeCounts(all map[string]int) []typeCount {
	plain := map[string]int{}
	for name, n := range all {
		name = typeName.ReplaceAllString(name, "")
		name = wordStart.ReplaceAllString(name, "$1 $2")
		plain[strings.ReplaceAll(name, "_", " ")] += n
	}
	var out []typeCount
	for _, name := range slices.Sorted(maps.Keys(plain)) {
		out = append(out, typeCount{name, number(float64(plain[name]), 0)})
	}
	return out
}

var (
	typeName  = regexp.MustCompile(`^(com\.samsung\.s?health\.|HK\w+?TypeIdentifier|hlth_center_|com\.google\.)`)
	wordStart = regexp.MustCompile(`([a-z])([A-Z])`)
)

func sentence(s string) string {
	if s == "" {
		return ""
	}
	return capital(s) + "."
}

// uploads counts what arrives now.
type uploads struct {
	sync.Mutex
	running int
}

func (u *uploads) start() bool {
	u.Lock()
	defer u.Unlock()
	if u.running >= maxUploads {
		return false
	}
	u.running++
	return true
}

func (u *uploads) end() {
	u.Lock()
	defer u.Unlock()
	u.running--
}

func (a *app) upload(w http.ResponseWriter, r *http.Request, v visitor) error {
	refuse := func(status int, text string) error { return a.oldPage(w, r, v, status, text) }
	if !a.uploads.start() {
		return refuse(http.StatusServiceUnavailable, "Other people are uploading right now. Try again in some minutes.")
	}
	defer a.uploads.end()
	if r.ContentLength > imports.MaxUpload+maxForm {
		return refuse(http.StatusRequestEntityTooLarge, sentence(imports.ErrTooBig.Error()))
	}
	r.Body = &arriving{r.Body, http.NewResponseController(w)}
	parts, err := r.MultipartReader()
	if err != nil {
		return refuse(http.StatusUnprocessableEntity, "Choose a file first.")
	}
	for {
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			return refuse(http.StatusUnprocessableEntity, "Choose a file first.")
		}
		if err != nil {
			return refuse(http.StatusBadRequest, "The file did not arrive completely. Try again.")
		}
		if part.FormName() != "file" {
			continue
		}
		if part.FileName() == "" {
			return refuse(http.StatusUnprocessableEntity, "Choose a file first.")
		}
		err = a.inbox.Add(r.Context(), v.TenantID, part)
		status := http.StatusUnprocessableEntity
		switch {
		case err == nil:
			a.soon(r.Context(), imports.JobName)
			http.Redirect(w, r, importPath+"?done=sent", http.StatusSeeOther)
			return nil
		case errors.Is(err, imports.ErrBusy):
			status = http.StatusConflict
		case errors.Is(err, imports.ErrFull):
			status = http.StatusInsufficientStorage
		case errors.Is(err, imports.ErrTooBig):
			status = http.StatusRequestEntityTooLarge
		case errors.Is(err, imports.ErrFormat):
			return refuse(status, "This file does not look like one of the exports below. Nothing was stored. Choose the ZIP file as you got it, without unpacking it.")
		case errors.Is(err, imports.ErrNotZip), errors.Is(err, imports.ErrTooMuch), errors.Is(err, imports.ErrPath), errors.Is(err, imports.ErrNames), errors.Is(err, imports.ErrLocked):
		case errors.Is(err, errArriving):
			return refuse(http.StatusBadRequest, "The file did not arrive completely. Try again.")
		default:
			return err
		}
		return refuse(status, sentence(err.Error()))
	}
}

var errArriving = errors.New("the upload broke off")

// arriving is the body of an upload. It allows any duration, but no standstill.
type arriving struct {
	io.ReadCloser
	control *http.ResponseController
}

func (b *arriving) Read(p []byte) (int, error) {
	until := time.Now().Add(time.Minute)
	if err := errors.Join(b.control.SetReadDeadline(until), b.control.SetWriteDeadline(until.Add(time.Minute))); err != nil {
		return 0, err
	}
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		if _, big := errors.AsType[*http.MaxBytesError](err); big {
			return n, imports.ErrTooBig
		}
		return n, errors.Join(errArriving, err)
	}
	return n, err
}

// CanUpload is used by the template: a file is taken only when none is being read.
func (p oldPage) CanUpload() bool {
	return !p.Off && (p.Current == nil || p.Current.State != "reading")
}
