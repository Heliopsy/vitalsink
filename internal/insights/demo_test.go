package insights

import (
	"testing"
	"time"

	"github.com/thereisnotime/vitalsink/internal/adapters/generic"
	"github.com/thereisnotime/vitalsink/internal/demo"
	"github.com/thereisnotime/vitalsink/internal/ingest"
	"github.com/thereisnotime/vitalsink/internal/summary"
)

// The whole way from uploads to insights, with the patterns named in internal/demo.
func TestDemoData(t *testing.T) {
	p := setup(t)
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	messages, err := demo.Messages(time.Date(2026, 6, 15, 0, 0, 0, 0, berlin))
	if err != nil {
		t.Fatal(err)
	}
	in := &ingest.Ingester{Pool: p.app, Parsers: map[string]ingest.Parser{"generic": generic.Parser}}
	for _, m := range messages {
		if _, err := in.Receive(t.Context(), p.id, ingest.Message{Adapter: "generic", Body: m.Body}); err != nil {
			t.Fatal(err)
		}
	}
	if err := summary.Rebuild(t.Context(), p.app); err != nil {
		t.Fatal(err)
	}
	rate := 185
	if err := SetMaxHeartRate(t.Context(), p.admin, p.name, &rate); err != nil {
		t.Fatal(err)
	}
	p.run()

	trend := p.results("trend")
	p.want(trend, "weight "+yesterday, "direction=falling")
	// The other two planted trends are smaller than the noise of twelve weeks with an
	// illness in between, so the honest answer is that nothing is clear.
	p.want(trend, "resting_heart_rate "+yesterday, "direction=none", "per_week=")
	p.want(trend, "hrv_rmssd "+yesterday, "direction=none", "per_week=")
	// The illness began on day 78 of 120, which is May 5.
	unusual := p.results("unusual_days")
	p.want(unusual, "resting_heart_rate 2026-05-06", "direction=high")
	p.want(unusual, "steps 2026-05-06", "direction=low")
	links := p.results("links")
	p.want(links, "sleep_duration/hrv_rmssd "+yesterday, "link=true")
	if rho, _ := links["sleep_duration/hrv_rmssd "+yesterday]["rho"].(float64); rho <= 0 {
		t.Error("short nights lower HRV in the demo data")
	}
	// The effect of workouts is in the data too. They happen on fixed weekdays, so it looks the
	// same as any other weekly habit and is not reported.
	p.want(links, "active_energy/resting_heart_rate "+yesterday, "link=false", "rho=")
	zones := p.results("workout_zones")
	var workouts int
	p.scan("SELECT count(*) FROM session WHERE kind = 'workout'", nil, &workouts)
	if len(zones) != workouts || workouts < 50 {
		t.Errorf("%d of %d workouts have zones", len(zones), workouts)
	}
	regular := p.results("sleep_regularity")["sleep "+yesterday]
	if index, _ := regular["index"].(float64); index < 70 || index > 95 {
		t.Errorf("sleep regularity is %v", regular)
	}
}
