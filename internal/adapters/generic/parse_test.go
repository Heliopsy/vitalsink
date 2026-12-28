package generic

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/thereisnotime/vitalsink/internal/ingest"
	"github.com/thereisnotime/vitalsink/internal/testdb"
)

var received = time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

func read(body string) (ingest.Batch, error) {
	return parse(ingest.Message{Body: []byte(body), ReceivedAt: received})
}

// examples returns the messages of the documentation.
func examples(t *testing.T) []string {
	t.Helper()
	doc, err := os.ReadFile("../../../docs/generic-format.md")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(string(doc), -1) {
		if strings.Contains(m[1], Format) {
			out = append(out, m[1])
		}
	}
	if len(out) != 2 {
		t.Fatalf("got %d examples", len(out))
	}
	return out
}

// spec: source-adapters/Generic upload format
func TestFirstErrorHasAPosition(t *testing.T) {
	t.Parallel()
	const secret = "98765"
	message := func(rest string) string { return `{"format":"vitalsink-generic-1","source":"x",` + rest + `}` }
	readings := func(r string) string {
		return message(`"readings":[{"metric":"weight","value":70,"unit":"kg","start":"2026-06-01T07:00:00Z"},` + r + `]`)
	}
	sleep := func(r string) string {
		return message(`"sleep":[{"start":"2026-06-01T00:00:00Z","end":"2026-06-01T08:00:00Z",` + r + `}]`)
	}
	workout := func(r string) string {
		return message(`"workouts":[{"activity":"running","start":"2026-06-01T00:00:00Z","end":"2026-06-01T08:00:00Z","details":` + r + `}]`)
	}
	for _, c := range []struct{ body, position, reason string }{
		{``, "", "empty"},
		{`{`, "", "not valid JSON"},
		{`[]`, "", "must be an object"},
		{`{}`, "format", "is missing"},
		{`{"format":"vitalsink-generic-1"}`, "source", "is missing"},
		{`{"format":"vitalsink-generic-98765"}`, "format", `must be "vitalsink-generic-1"`},
		{`{"source":"a/98765"}`, "source", "must be a name"},
		{`{"source":null}`, "source", "must be a name"},
		{message(`"readings":[]`) + `98765`, "", "something follows"},
		{message(`"readings":{}`), "readings", "must be an array"},
		{message(`"readings":[],"readings":[]`), "readings", "twice"},
		{message(`"extra":98765`), "extra", "not a known field"},
		{message(`"98765":1`), "", "unknown field"},
		{message(`"heart rate 98765":1`), "", "unknown field"},
		{readings(`98765`), "readings[1]", "must be an object"},
		{readings(`{"metric":"weight","value":70,"unit":"kg"}`), "readings[1].start", "is missing"},
		{readings(`{"metric":"98765"}`), "readings[1].metric", "not a known metric"},
		{readings(`{"metric":"sleep_duration"}`), "readings[1].metric", "not a known metric"},
		{readings(`{"value":"98765"}`), "readings[1].value", "must be a number"},
		{readings(`{"value":98765e400}`), "readings[1].value", "must be from"},
		{readings(`{"value":98765`), "readings", "not valid JSON"},
		{readings(`{"value":98765,,}`), "readings[1]", "not valid JSON, at byte"},
		{readings(`{"start":"98765"}`), "readings[1].start", "must be a time"},
		{readings(`{"start":"2026-06-01T07:00:00"}`), "readings[1].start", "must be a time"},
		{readings(`{"start":"2026-02-30T07:00:00Z"}`), "readings[1].start", "must be a time"},
		{readings(`{"start":"2026-06-01T07:00:00+19:00"}`), "readings[1].start", "must be a time"},
		{readings(`{"start":"1969-12-31T23:59:59Z"}`), "readings[1].start", "before 1970"},
		{readings(`{"start":"2026-06-12T07:00:00Z"}`), "readings[1].start", "in the future"},
		{readings(`{"updated":"2027-06-12T07:00:00Z"}`), "readings[1].updated", "in the future"},
		{readings(`{"id":""}`), "readings[1].id", "must be 1 to 200"},
		{readings(`{"metric":"weight","value":98765,"unit":"km","start":"2026-06-01T07:00:00Z"}`), "readings[1].unit", "use: g, kg, lb, st"},
		{readings(`{"metric":"weight","value":-98765,"unit":"kg","start":"2026-06-01T07:00:00Z"}`), "readings[1].value", "below 0"},
		{readings(`{"metric":"steps","value":1,"unit":"count","start":"2026-06-01T07:00:00Z","end":"2026-06-01T06:00:00Z"}`), "readings[1].end", "before the start"},
		// The first one counts, although the second one is a wrong type.
		{readings(`{"metric":"weight","value":-1,"unit":"kg","start":"2026-06-01T07:00:00Z"},{"value":"98765"}`), "readings[1].value", "below 0"},
		{message(`"sleep":[{"start":"2026-06-01T07:00:00Z","end":"2026-06-01T07:00:00Z"}]`), "sleep[0].end", "not after the start"},
		{message(`"sleep":[{"activity":"98765"}]`), "sleep[0].activity", "not a known field"},
		{sleep(`"stages":[{"stage":"98765"}]`), "sleep[0].stages[0].stage", "must be one of"},
		{sleep(`"stages":[{"stage":"rem","start":"2026-05-31T23:00:00Z","end":"2026-06-01T01:00:00Z"}]`), "sleep[0].stages", "between"},
		{sleep(`"stages":[{"stage":"rem","start":"2026-06-01T01:00:00Z","end":"2026-06-01T03:00:00Z"},{"stage":"deep","start":"2026-06-01T02:00:00Z","end":"2026-06-01T04:00:00Z"}]`), "sleep[0].stages[1].start", "previous stage"},
		{message(`"workouts":[{"start":"2026-06-01T00:00:00Z","end":"2026-06-01T08:00:00Z"}]`), "workouts[0].activity", "is missing"},
		{message(`"workouts":[{"stages":[]}]`), "workouts[0].stages", "not a known field"},
		{workout(`{"totals":{"steps":98765}}`), "workouts[0].details.totals.steps", "not a known field"},
		{workout(`{"curve":[{"t":0},{"hr":98765}]}`), "workouts[0].details.curve[1].t", "is missing"},
		{workout(`{"curve":[{"t":5},{"t":5}]}`), "workouts[0].details.curve[1].t", "previous point"},
		{workout(`{"curve":[{"lat":98765}]}`), "workouts[0].details.curve[0].lat", "must be from -90 to 90"},
		{message(`"deletions":[{"type":"98765"}]`), "deletions[0].type", "must be reading"},
		{message(`"deletions":["98765"]`), "deletions[0]", "must be an object"},
		{message(`"deletions":[` + strings.Repeat(`{"type":"sleep","id":"1"},`, 500) + `{"type":"sleep","id":"1"}]`), "deletions", "more than 500"},
	} {
		_, err := read(c.body)
		p, ok := errors.AsType[*problem](err)
		if !ok || p.position != c.position || !strings.Contains(p.reason, c.reason) {
			t.Errorf("%.200s: got %v, want %q at %q", c.body, err, c.reason, c.position)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%.200s: the error repeats the value: %v", c.body, err)
		}
	}
}

func TestExampleBecomesCommonRecords(t *testing.T) {
	t.Parallel()
	b, err := read(examples(t)[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Readings) != 4 || len(b.Sessions) != 2 {
		t.Fatalf("got %d readings, %d sessions", len(b.Readings), len(b.Sessions))
	}
	watch := ingest.Source{Provider: "generic", Device: "My watch"}
	hr := b.Readings[0]
	if hr.Source != watch || hr.ID != "My watch/reading/heart_rate@2026-06-01T06:00:00Z" || !hr.Version.Equal(received) ||
		!hr.End.Equal(hr.Start) || hr.OffsetMinutes == nil || *hr.OffsetMinutes != 120 {
		t.Errorf("heart rate: got %+v", hr)
	}
	if steps := b.Readings[1]; steps.End.Sub(steps.Start) != time.Hour {
		t.Errorf("steps: got %+v", steps)
	}
	night, run := b.Sessions[0], b.Sessions[1]
	if night.ID != "My watch/sleep/night-1" || night.Kind != ingest.Sleep || len(night.Stages) != 3 || night.Version.Equal(received) {
		t.Errorf("sleep: got %+v", night)
	}
	var details struct {
		Totals map[string]float64
		Curve  []map[string]float64
	}
	if err := json.Unmarshal(run.Details, &details); err != nil {
		t.Fatal(err)
	}
	if run.Activity != "running" || details.Totals["distance_m"] != 5000 || len(details.Curve) != 2 ||
		!maps.Equal(details.Curve[1], map[string]float64{"t": 10, "hr": 104, "speed": 2.8, "power": 240}) {
		t.Errorf("workout: got %+v", run)
	}

	b, err = read(`{"sleep":[{"start":"2026-06-01T00:00:00+01:00","end":"2026-06-01T08:00:00+02:00"}],
		"readings":[{"metric":"weight","value":70,"unit":"kg","start":"2026-06-01T07:00:00Z"},
			{"metric":"weight","value":70,"unit":"kg","start":"2026-06-01T07:00:00+00:00"}],
		"source":"x","format":"vitalsink-generic-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if o := b.Sessions[0].OffsetMinutes; o == nil || *o != 120 {
		t.Error("sleep must use the offset at its end")
	}
	if b.Readings[0].OffsetMinutes != nil || b.Readings[1].OffsetMinutes == nil {
		t.Error("Z must mean an unknown local time, +00:00 a known one")
	}
}

func TestMetricsMatchTheCatalogue(t *testing.T) {
	t.Parallel()
	rows, err := testdb.Pool(t, testdb.New(t).AppURL).Query(t.Context(), "SELECT name, unit FROM metric WHERE name NOT IN ('sleep_duration', 'workout_duration')")
	if err != nil {
		t.Fatal(err)
	}
	catalogue := map[string]string{}
	var name, unit string
	if _, err := pgx.ForEachRow(rows, []any{&name, &unit}, func() error { catalogue[name] = unit; return nil }); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(catalogue, metrics) {
		t.Errorf("the catalogue changed, update metrics, the schema and docs/generic-format.md:\n%v\n%v", catalogue, metrics)
	}
}

// Changes the full example in every place and expects the same verdict from both.
//
// spec: source-adapters/Generic upload format
func TestSchemaMatchesParser(t *testing.T) {
	t.Parallel()
	file, err := os.ReadFile("../../../docs/generic-format.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(file, &root); err != nil {
		t.Fatal(err)
	}
	s := schema{t, root["$defs"].(map[string]any)}
	accepted, refused := 0, 0
	compare := func(what string, doc any) {
		t.Helper()
		body, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		_, err = read(string(body))
		if err != nil && strings.Contains(err.Error(), "previous point") {
			return // a schema cannot say this
		}
		if s.valid(root, doc) != (err == nil) {
			t.Errorf("%s: the schema says %v, the parser %v", what, err != nil, err)
		}
		if err == nil {
			accepted++
		} else {
			refused++
		}
	}

	var full map[string]any
	if err := json.Unmarshal([]byte(examples(t)[0]), &full); err != nil {
		t.Fatal(err)
	}
	full["deletions"] = []any{map[string]any{"type": "reading", "id": "1"}}
	compare("the example", full)

	values := []any{nil, true, "", "text", "ä", strings.Repeat("a", 60), strings.Repeat("a", 61), strings.Repeat("a", 201), "a/b", "a\x7f",
		-1.0, 0.0, 91.0, 181.0, 1e9, 1.1e9, -1.1e9, []any{}, map[string]any{}, []any{1.0}, "2026-06-01", "2026-06-01T07:00:00", "2026-13-01T07:00:00Z"}
	mutate(full, "", func(path string, set func(any), remove func()) {
		for _, v := range values {
			set(v)
			compare(fmt.Sprintf("%s = %.70q", path, fmt.Sprint(v)), full)
		}
		if remove != nil {
			remove()
			compare(path+" removed", full)
		}
	}, func(path string, object map[string]any) {
		object["extra"] = 1.0
		compare(path+" with another field", full)
		delete(object, "extra")
	})

	one := func(r map[string]any) map[string]any {
		return map[string]any{"format": Format, "source": "x", "readings": []any{r}}
	}
	units := map[string]bool{"cal": true}
	for _, u := range metrics {
		for _, from := range ingest.UnitsFor(u) {
			units[from] = true
		}
	}
	names := slices.Collect(maps.Keys(metrics))
	for _, metric := range append(names, "sleep_duration", "workout_duration") {
		for unit := range units {
			compare(metric+" in "+unit, one(map[string]any{"metric": metric, "value": 1.0, "unit": unit, "start": "2026-06-01T07:00:00Z"}))
		}
		if u := metrics[metric]; u != "" {
			compare(metric+" below 0", one(map[string]any{"metric": metric, "value": -1.0, "unit": u, "start": "2026-06-01T07:00:00Z"}))
		}
	}
	for _, list := range []string{"readings", "sleep", "workouts", "deletions"} {
		item := full[list].([]any)[0]
		for _, n := range []int{100, 101, 500, 501} {
			compare(fmt.Sprintf("%d %s", n, list), map[string]any{"format": Format, "source": "x", list: slices.Repeat([]any{item}, n)})
		}
	}
	if accepted < 100 || refused < 500 {
		t.Errorf("only %d accepted and %d refused messages compared", accepted, refused)
	}
}

// mutate visits every value of a document and puts it back afterwards.
func mutate(v any, path string, value func(path string, set func(any), remove func()), object func(string, map[string]any)) {
	switch v := v.(type) {
	case map[string]any:
		object(path, v)
		for _, k := range slices.Sorted(maps.Keys(v)) {
			old := v[k]
			value(path+"."+k, func(n any) { v[k] = n }, func() { delete(v, k) })
			v[k] = old
			mutate(old, path+"."+k, value, object)
		}
	case []any:
		for i, old := range v {
			at := fmt.Sprintf("%s[%d]", path, i)
			value(at, func(n any) { v[i] = n }, nil)
			v[i] = old
			mutate(old, at, value, object)
		}
	}
}

// schema understands only the keywords our schema uses and fails on any other, so that
// nothing in it stays unchecked. That is small enough to do without a dependency.
type schema struct {
	t    *testing.T
	defs map[string]any
}

func (s schema) valid(rule map[string]any, v any) bool {
	text, isText := v.(string)
	number, isNumber := v.(float64)
	object, isObject := v.(map[string]any)
	array, isArray := v.([]any)
	ok := true
	for keyword, want := range rule {
		switch keyword {
		case "$schema", "$defs", "title", "description":
		case "$ref":
			ok = ok && s.valid(s.defs[strings.TrimPrefix(want.(string), "#/$defs/")].(map[string]any), v)
		case "type":
			ok = ok && map[string]bool{"string": isText, "number": isNumber, "object": isObject, "array": isArray}[want.(string)]
		case "const":
			ok = ok && reflect.DeepEqual(v, want)
		case "enum":
			ok = ok && slices.ContainsFunc(want.([]any), func(w any) bool { return reflect.DeepEqual(v, w) })
		case "not":
			ok = ok && !s.valid(want.(map[string]any), v)
		case "pattern":
			ok = ok && (!isText || utf8.ValidString(text) && regexp.MustCompile(want.(string)).MatchString(text))
		case "format":
			_, err := time.Parse(time.RFC3339, text)
			ok = ok && (!isText || err == nil)
		case "minimum":
			ok = ok && (!isNumber || number >= want.(float64))
		case "maximum":
			ok = ok && (!isNumber || number <= want.(float64))
		case "maxItems":
			ok = ok && (!isArray || float64(len(array)) <= want.(float64))
		case "items":
			for _, item := range array {
				ok = ok && s.valid(want.(map[string]any), item)
			}
		case "required":
			for _, name := range want.([]any) {
				_, found := object[name.(string)]
				ok = ok && (!isObject || found)
			}
		case "properties":
			for name, r := range want.(map[string]any) {
				if member, found := object[name]; found {
					ok = ok && s.valid(r.(map[string]any), member)
				}
			}
		case "additionalProperties":
			known, _ := rule["properties"].(map[string]any)
			for name := range object {
				_, found := known[name]
				ok = ok && (found || want.(bool))
			}
		case "allOf":
			for _, r := range want.([]any) {
				ok = ok && s.valid(r.(map[string]any), v)
			}
		case "if":
			ok = ok && (!s.valid(want.(map[string]any), v) || s.valid(rule["then"].(map[string]any), v))
		case "then": // see "if"
		default:
			s.t.Fatalf("the test does not know the keyword %q", keyword)
		}
	}
	return ok
}
