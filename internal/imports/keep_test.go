package imports_test // the export knows all formats, so it cannot be used from inside

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/heliopsy/vitalsink/internal/adapters"
	"github.com/heliopsy/vitalsink/internal/db"
	"github.com/heliopsy/vitalsink/internal/export"
	"github.com/heliopsy/vitalsink/internal/identity"
	"github.com/heliopsy/vitalsink/internal/imports"
	"github.com/heliopsy/vitalsink/internal/ingest"
	"github.com/heliopsy/vitalsink/internal/testdb"
)

// What vitalsink cannot show yet is still in the file that people download, for every format.
//
// spec: history-import/Everything about health is kept
func TestKeptDataIsInTheDownload(t *testing.T) {
	t.Parallel()
	for name, files := range map[string]map[string]string{
		"google-takeout": {
			"Takeout/Google Health/Physical Activity_GoogleData/Weight/weight.csv": "timestamp,weight grams,data source\n2026-03-10T07:00:00Z,71400,Scale\n",
			"Takeout/Google Health/Menstrual Health/menstrual_health_cycles.csv":   "id,cycle\n1,keep-me\n",
			"Takeout/Google Health/Social/friends.csv":                             "name\nleave-me\n",
		},
		"samsung-export": {
			"x/com.samsung.shealth.food_info.20260310.csv":   "com.samsung.shealth.food_info,1,1\nname,datauuid\nkeep-me,f1,\n",
			"x/com.samsung.shealth.social.feed.20260310.csv": "com.samsung.shealth.social.feed,1,1\nname,datauuid\nleave-me,f1,\n",
		},
		"apple-export": {
			"apple_health_export/export.xml":                          `<HealthData><Record type="HKCategoryTypeIdentifierMindfulSession" value="keep-me"/></HealthData>`,
			"apple_health_export/electrocardiograms/ecg_2026.csv":     "keep-me-too",
			"apple_health_export/clinical-records/Observation-1.json": `{"a":"keep-me"}`,
		},
		"xiaomi-export": {
			"20260310_1_MiFitness_hlth_center_fitness_data.csv": "Uid,Sid,Key,Time,Value,UpdateTime\n1,2,blood_pressure,1773144000,\"{\"\"note\"\":\"\"keep-me\"\"}\",1773144000\n",
			"20260310_1_MiFitness_hlthappUserFeedback.csv":      "uid,text\n1,leave-me\n",
		},
		"zepp-export": {
			"1/HEARTRATE_AUTO/HEARTRATE_AUTO_1773144000000.csv": "date,time,heartRate,note\n2026-03-10,08:00,60,keep-me\n",
			"1/USER/USER_1773144000000.csv":                     "userId,gender,nickName\n1,1,leave-me\n",
		},
		"garmin-export": {
			"DI_CONNECT/DI-Connect-Metrics/HillScore_20260101_20260411_1.json": `[{"note":"keep-me"}]`,
			"DI_CONNECT/DI-Connect-User/user_profile.json":                     `{"firstName":"leave-me","gender":"FEMALE"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, ctx := testdb.New(t), t.Context()
			admin := testdb.Pool(t, d.AdminURL)
			if err := identity.CreateTenant(ctx, admin, "anna", "Europe/Berlin"); err != nil {
				t.Fatal(err)
			}
			anna, err := identity.TenantID(ctx, admin, "anna")
			if err != nil {
				t.Fatal(err)
			}
			in := &ingest.Ingester{Pool: testdb.Pool(t, d.AppURL), Parsers: adapters.Parsers}
			inbox, err := imports.NewInbox(t.TempDir(), in)
			if err != nil {
				t.Fatal(err)
			}
			if err := inbox.Add(ctx, anna, bytes.NewReader(zipped(t, files))); err != nil {
				t.Fatal(err)
			}
			if err := inbox.Run(ctx); err != nil {
				t.Fatal(err)
			}
			var list []imports.Import
			err = db.InTenant(ctx, in.Pool, anna, func(tx pgx.Tx) (err error) {
				list, err = inbox.List(ctx, tx, anna, 10)
				return err
			})
			if err != nil || len(list) != 1 {
				t.Fatal(list, err)
			}
			i := list[0]
			if i.Format != name || i.Status != "done" || i.Result.FailedParts != 0 || len(i.Result.Kept) == 0 {
				t.Errorf("%+v", i)
			}
			if strings.Contains(strings.Join(values(files), ""), "leave-me") && len(i.Result.LeftOut) == 0 {
				t.Error("does not say what was left out")
			}
			var out bytes.Buffer
			err = db.InTenant(ctx, in.Pool, anna, func(tx pgx.Tx) error {
				return export.Archive(ctx, tx, anna, "anna", time.UTC, &out)
			})
			if err != nil {
				t.Fatal(err)
			}
			originals := unpack(t, out.Bytes())
			if !strings.Contains(originals, "keep-me") || strings.Contains(originals, "leave-me") {
				t.Errorf("originals: %s", originals)
			}
			if name == "apple-export" && !strings.Contains(originals, "keep-me-too") {
				t.Error("the electrocardiogram is lost")
			}
		})
	}
}

func zipped(t *testing.T, files map[string]string) []byte {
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
	return b.Bytes()
}

func values(m map[string]string) (out []string) {
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// unpack returns all files in originals/ as one text.
func unpack(t *testing.T, file []byte) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, f := range z.File {
		if !strings.HasPrefix(f.Name, "originals/") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(&all, r); err != nil { //nolint:gosec // made by this test
			t.Fatal(err)
		}
		_ = r.Close()
	}
	return all.String()
}
