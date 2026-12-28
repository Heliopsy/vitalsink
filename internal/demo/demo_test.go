package demo

import (
	"bytes"
	"testing"
	"time"

	"github.com/thereisnotime/vitalsink/internal/adapters/generic"
	"github.com/thereisnotime/vitalsink/internal/ingest"
)

func TestMessagesAreValidAndRepeatable(t *testing.T) {
	t.Parallel()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	// Both clock changes of the year are within reach of one of the two.
	for _, last := range []time.Time{time.Date(2026, 5, 31, 0, 0, 0, 0, berlin), time.Date(2026, 12, 1, 0, 0, 0, 0, berlin)} {
		messages, err := Messages(last)
		if err != nil {
			t.Fatal(err)
		}
		again, err := Messages(last)
		if err != nil {
			t.Fatal(err)
		}
		if len(messages) != 2*Days-3 {
			t.Errorf("got %d messages", len(messages))
		}
		type span struct{ low, high float64 }
		plausible := map[string]span{
			"heart_rate": {38, 190}, "resting_heart_rate": {45, 75}, "hrv_rmssd": {12, 80}, "weight": {74, 82},
			"steps": {1, 12000}, "distance": {1, 9000}, "active_energy": {0, 700}, "resting_energy": {70, 70},
		}
		seen := map[string]int{}
		activities := map[string]int{}
		steps := map[string]float64{}
		for i, m := range messages {
			if !bytes.Equal(m.Body, again[i].Body) {
				t.Fatalf("message %d differs the second time", i)
			}
			b, err := generic.Parser.Parse(ingest.Message{Body: m.Body, ReceivedAt: last.AddDate(0, 0, 1)})
			if err != nil {
				t.Fatalf("message %d: %v", i, err)
			}
			for _, r := range b.Readings {
				p, ok := plausible[r.Metric]
				if !ok || r.Value < p.low || r.Value > p.high {
					t.Errorf("message %d: %s is %v", i, r.Metric, r.Value)
				}
				seen[r.Metric]++
				if r.Metric == "steps" {
					steps[m.Source] += r.Value
				}
			}
			for _, s := range b.Sessions {
				activities[s.Kind+s.Activity]++
			}
		}
		for metric := range plausible {
			if seen[metric] == 0 {
				t.Errorf("no %s", metric)
			}
		}
		if seen["heart_rate"] < 30000 || activities["sleep"] != Days-2 || activities["workoutrunning"] < 20 ||
			activities["workoutcycling"] < 10 || activities["workoutstrength_training"] < 10 {
			t.Errorf("got %v, %v", seen, activities)
		}
		if average := steps[Watch] / Days; average < 6000 || average > 14000 || steps[Phone] >= steps[Watch] {
			t.Errorf("got steps %v", steps)
		}
	}
}
