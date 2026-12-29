package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Short notes of a person about their own days. They are private: no picture and no log has them.

const (
	notesPath = "/notes"
	maxNote   = 80
)

func (a *app) noteRoutes() {
	a.page("GET "+notesPath, func(w http.ResponseWriter, r *http.Request, v visitor) error {
		return a.notesPage(w, r, v, nil, "")
	})
	a.page("POST "+notesPath, a.saveNote)
	a.page("POST "+notesPath+"/remove", a.removeNote)
}

type note struct {
	ID          int64
	First, Last time.Time
	Text        string
}

// noteRow is one note as text. Address opens it for editing.
type noteRow struct {
	ID            int64
	Text, When    string
	Address, Open string // Open is its first day, empty if that has not come yet
}

type noteForm struct{ ID, From, To, Text string }

type notesView struct {
	Form   noteForm
	Most   int
	Oldest string
	Rows   []noteRow
}

// notes returns what was written about the days from..to, the latest first.
func (q query) notes(from, to time.Time) ([]note, error) {
	rows, _ := q.tx.Query(q.ctx, `SELECT id, first_day, last_day, text FROM day_note
		WHERE first_day <= $2 AND last_day >= $1 ORDER BY first_day DESC, id DESC`, from, to)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[note])
}

func (q query) noteRows(from, to int) ([]noteRow, error) {
	list, err := q.notes(q.date(from), q.date(to))
	out := make([]noteRow, len(list))
	for i, n := range list {
		out[i] = noteRow{ID: n.ID, Text: n.Text, When: q.show.span(n.First, n.Last), Address: fmt.Sprintf("%s?edit=%d", notesPath, n.ID)}
		if !n.First.After(q.today) {
			out[i].Open = dayAddress(n.First)
		}
	}
	return out, err
}

// noteSlots puts the notes on the marks of the charts whose days they are about.
func (q query) noteSlots(p period) error {
	list, err := q.notes(q.date(p.from[0]), q.today)
	if err != nil {
		return err
	}
	for i := range p.Slots {
		last := q.today
		if i+1 < len(p.from) {
			last = q.date(p.from[i+1] - 1)
		}
		var texts []string
		for k := len(list) - 1; k >= 0; k-- { // the oldest first
			if n := list[k]; !n.First.After(last) && !n.Last.Before(q.date(p.from[i])) {
				texts = append(texts, n.Text)
			}
		}
		p.Slots[i].Note = strings.Join(texts, "; ")
	}
	return nil
}

// noteFuture is how many days ahead a note can be, for a journey that is planned.
const noteFuture = 366

// notesPage shows all notes and the form. typed is what was refused, nil for none.
func (a *app) notesPage(w http.ResponseWriter, r *http.Request, v visitor, typed *noteForm, problem string) error {
	d := notesView{Most: maxNote, Oldest: "1970-01-01"}
	err := a.in(r.Context(), v, func(tx pgx.Tx) (err error) {
		q := newQuery(r.Context(), tx, v)
		if d.Rows, err = q.noteRows(-longest*5, noteFuture+1); err != nil || typed != nil {
			return err
		}
		day := q.today
		if t, err := time.Parse(time.DateOnly, r.FormValue("day")); err == nil {
			day = t
		}
		d.Form.From = day.Format(time.DateOnly)
		id, err := strconv.ParseInt(r.FormValue("edit"), 10, 64)
		if err != nil {
			return nil //nolint:nilerr // a new note
		}
		var n note
		err = tx.QueryRow(r.Context(), "SELECT id, first_day, last_day, text FROM day_note WHERE id = $1", id).Scan(&n.ID, &n.First, &n.Last, &n.Text)
		if errors.Is(err, pgx.ErrNoRows) {
			problem = "This note does not exist any more."
			return nil
		}
		d.Form = noteForm{strconv.FormatInt(n.ID, 10), n.First.Format(time.DateOnly), n.Last.Format(time.DateOnly), n.Text}
		return err
	})
	if err != nil {
		return err
	}
	status := http.StatusOK
	if problem != "" {
		status = http.StatusUnprocessableEntity
	}
	if typed != nil {
		d.Form = *typed
	}
	done := map[string]string{"saved": "The note is saved.", "removed": "The note is removed."}[r.URL.Query().Get("done")]
	return a.render(w, status, view{Title: "Notes", Page: "notes", Visitor: &v, Notice: done, Error: problem, Data: d})
}

// read checks what was typed. An empty last day means one day.
func (f noteForm) read(today time.Time) (n note, err error) {
	if n.Text, err = cleanLine(f.Text, "note", maxNote); err != nil {
		return n, err
	}
	if n.Text == "" {
		return n, errors.New("write a few words, for example: sick")
	}
	if n.First, err = time.Parse(time.DateOnly, f.From); err != nil {
		return n, errors.New("choose the day of the note")
	}
	n.Last = n.First
	if f.To != "" {
		if n.Last, err = time.Parse(time.DateOnly, f.To); err != nil {
			return n, errors.New("there is no such last day")
		}
	}
	if n.Last.Before(n.First) {
		return n, errors.New("the last day is before the first one")
	}
	if n.First.Year() < 1970 || n.Last.After(today.AddDate(0, 0, noteFuture)) {
		return n, errors.New("a note can be about days from 1970 to one year from now")
	}
	if f.ID != "" {
		if n.ID, err = strconv.ParseInt(f.ID, 10, 64); err != nil {
			return n, errNoNote
		}
	}
	return n, nil
}

var errNoNote = errors.New("this note does not exist any more")

func (a *app) saveNote(w http.ResponseWriter, r *http.Request, v visitor) error {
	form := noteForm{r.PostFormValue("id"), r.PostFormValue("from"), r.PostFormValue("to"), r.PostFormValue("text")}
	err := a.in(r.Context(), v, func(tx pgx.Tx) error {
		n, err := form.read(newQuery(r.Context(), tx, v).today)
		if err != nil {
			return err
		}
		if form.ID == "" {
			_, err = tx.Exec(r.Context(), "INSERT INTO day_note (tenant_id, first_day, last_day, text) VALUES ($1, $2, $3, $4)", v.TenantID, n.First, n.Last, n.Text)
			return err
		}
		tag, err := tx.Exec(r.Context(), "UPDATE day_note SET first_day = $2, last_day = $3, text = $4 WHERE id = $1", n.ID, n.First, n.Last, n.Text)
		if err == nil && tag.RowsAffected() == 0 {
			form.ID = "" // saving again makes a new one, so nothing typed is lost
			return errNoNote
		}
		return err
	})
	if text, ok := problem(err); ok {
		return a.notesPage(w, r, v, &form, text)
	}
	if err != nil {
		return err
	}
	http.Redirect(w, r, notesPath+"?done=saved", http.StatusSeeOther)
	return nil
}

func (a *app) removeNote(w http.ResponseWriter, r *http.Request, v visitor) error {
	id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if err != nil {
		return a.notesPage(w, r, v, nil, "Choose a note from the list.")
	}
	err = a.in(r.Context(), v, func(tx pgx.Tx) error {
		// Removing twice is no mistake.
		_, err := tx.Exec(r.Context(), "DELETE FROM day_note WHERE id = $1", id)
		return err
	})
	if err != nil {
		return err
	}
	http.Redirect(w, r, notesPath+"?done=removed", http.StatusSeeOther)
	return nil
}
