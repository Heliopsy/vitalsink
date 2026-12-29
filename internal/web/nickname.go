package web

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"
)

const maxNickname = 40

const (
	joiner     = '\u200d' // makes one emoji of several
	nonJoiner  = '\u200c' // Persian needs it inside words
	unreadable = '\ufffd'
)

// Characters that count as letters or symbols but show nothing.
var blanks = []rune{'\u115f', '\u1160', '\u2800', '\u3164', '\uffa0'}

func cleanNickname(s string) (string, error) { return cleanLine(s, "nickname", maxNickname) }

// cleanLine returns a nickname or note as it is stored. Anything that could hide or turn around
// the text beside it is refused, not removed, so that people know what happened.
func cleanLine(s, what string, most int) (string, error) {
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("this %s has a character that cannot be stored", what)
	}
	s = strings.Join(strings.FieldsFunc(norm.NFC.String(s), func(r rune) bool { return unicode.Is(unicode.Zs, r) }), " ")
	if s == "" {
		return "", nil
	}
	marks, visible := 0, false
	for _, r := range s {
		switch {
		case r == joiner || r == nonJoiner:
		case r == unreadable || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Zl, unicode.Zp) || slices.Contains(blanks, r):
			return "", fmt.Errorf("a %s cannot have invisible characters, line breaks or characters that change the direction of text", what)
		case unicode.Is(unicode.M, r):
			// No language needs more on one letter. Hundreds would cover the page.
			if marks++; marks > 4 {
				return "", fmt.Errorf("this %s has too many accents on one letter", what)
			}
			continue
		case r != ' ':
			visible = true
		}
		marks = 0
	}
	if !visible {
		return "", fmt.Errorf("this %s would show nothing", what)
	}
	if n := utf8.RuneCountInString(s); n > most {
		return "", fmt.Errorf("a %s can have up to %d characters, and an emoji can count as several", what, most)
	}
	return s, nil
}

func (a *app) changeNickname(w http.ResponseWriter, r *http.Request, v visitor) error {
	name, err := cleanNickname(r.PostFormValue("nickname"))
	if text, ok := problem(err); ok {
		return a.settingsPage(w, r, v, http.StatusUnprocessableEntity, text+" Nothing was changed.")
	}
	err = a.in(r.Context(), v, func(tx pgx.Tx) error {
		if name == "" {
			_, err := tx.Exec(r.Context(), "DELETE FROM nickname WHERE tenant_id = $1", v.TenantID)
			return err
		}
		_, err := tx.Exec(r.Context(), `INSERT INTO nickname (tenant_id, name) VALUES ($1, $2)
			ON CONFLICT (tenant_id) DO UPDATE SET name = excluded.name`, v.TenantID, name)
		return err
	})
	if err != nil {
		return err
	}
	http.Redirect(w, r, "/settings?done=nickname", http.StatusSeeOther)
	return nil
}

// Shown is what the person is called on their own pages.
func (v visitor) Shown() string {
	if v.Nickname != "" {
		return v.Nickname
	}
	return v.Name
}

// Initial is the first character as a person sees it, with its accents. An emoji can be made
// of several.
func (v visitor) Initial() string {
	s := v.Shown()
	var last rune
	flags := 0
	for i, r := range s {
		flag := r >= 0x1f1e6 && r <= 0x1f1ff // two of these are one flag
		if flag {
			flags++
		}
		more := i == 0 || r == joiner || last == joiner || unicode.Is(unicode.M, r) || r >= 0x1f3fb && r <= 0x1f3ff || flag && flags == 2
		if !more {
			return s[:i]
		}
		last = r
	}
	return s
}
