package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/imports"
)

// A maker sends its file only when the person asks for it. Whoever brought one in once is
// reminded to do it again, or its data ends there without anybody noticing.

const usualReminder = 90 // days

var reminderChoices = []struct {
	Days int
	Text string
}{{30, "Every month"}, {usualReminder, "Every 3 months"}, {180, "Every 6 months"}, {365, "Every year"}, {0, "Never"}}

// fileReminder is a format of which a person brought in at least one file.
type fileReminder struct {
	Format, Title, Address string
	Last                   time.Time // when the last file was read
	Days                   int       // 0 for never
}

func (f fileReminder) due(now, since time.Time) bool {
	return f.Days > 0 && now.Sub(since) >= time.Duration(f.Days)*oneDay
}

// Ago and When are for the templates.
func (f fileReminder) Ago() string { return ago(time.Since(f.Last)) }

func (f fileReminder) Choices() []option {
	var out []option
	for _, c := range reminderChoices {
		out = append(out, option{Value: strconv.Itoa(c.Days), Text: c.Text, On: c.Days == f.Days})
	}
	return out
}

func fileReminders(ctx context.Context, tx pgx.Tx) ([]fileReminder, error) {
	rows, _ := tx.Query(ctx, `SELECT i.format, max(i.finished_at), coalesce(max(r.days), $1)::int
		FROM import i LEFT JOIN import_reminder r ON r.tenant_id = i.tenant_id AND r.format = i.format
		WHERE i.status = 'done' AND i.finished_at IS NOT NULL GROUP BY i.format ORDER BY i.format`, usualReminder)
	var out []fileReminder
	var f fileReminder
	_, err := pgx.ForEachRow(rows, []any{&f.Format, &f.Last, &f.Days}, func() error {
		f.Title, f.Address = cmp.Or(imports.Title(f.Format), f.Format), importPath
		if i := slices.IndexFunc(oldSources, func(s oldSource) bool { return s.Format == f.Format }); i >= 0 {
			f.Address += "#" + oldSources[i].Slug
		}
		out = append(out, f)
		return nil
	})
	return out, err
}

func (a *app) reminderRoutes() {
	a.page("POST "+importPath+"/reminders", func(w http.ResponseWriter, r *http.Request, v visitor) error {
		if err := r.ParseForm(); err != nil {
			return a.oldPage(w, r, v, http.StatusUnprocessableEntity, "The form did not arrive complete. Nothing was changed.")
		}
		err := a.in(r.Context(), v, func(tx pgx.Tx) error {
			// Only formats of this person count, whatever the form names.
			list, err := fileReminders(r.Context(), tx)
			if err != nil {
				return err
			}
			for _, f := range list {
				chosen := r.PostForm.Get(f.Format)
				if !slices.ContainsFunc(f.Choices(), func(o option) bool { return o.Value == chosen && !o.On }) {
					continue
				}
				if _, err := tx.Exec(r.Context(), `INSERT INTO import_reminder (tenant_id, format, days) VALUES ($1, $2, $3::text::smallint)
					ON CONFLICT (tenant_id, format) DO UPDATE SET days = excluded.days`, v.TenantID, f.Format, chosen); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		http.Redirect(w, r, importPath+"?done=reminders#reminders", http.StatusSeeOther)
		return nil
	})
}
