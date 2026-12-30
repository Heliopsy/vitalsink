package demo

import (
	"bytes"
	"testing"
	"time"

	"github.com/heliopsy/vitalsink/internal/adapters/generic"
	"github.com/heliopsy/vitalsink/internal/ingest"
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
			"body_battery_wake": {5, 100}, "body_battery_highest": {5, 100}, "body_battery_lowest": {5, 60}, "bmi": {22, 26},
			"stress_rest": {380, 460}, "stress_low": {180, 300}, "stress_medium": {60, 120}, "stress_high": {15, 35}, "sedentary_time": {540, 580},
			"step_goal": {8000, 8000}, "intensity_goal": {150, 150}, "sleep_need": {400, 540}, "fitness_age": {34, 38},
			"readiness_score": {5, 98}, "training_load": {200, 600}, "endurance_score": {5000, 5900}, "recovery_time": {0, 1200},
			"race_time_5k": {23, 27}, "race_time_10k": {49, 55}, "race_time_half_marathon": {110, 121}, "race_time_marathon": {235, 254},
			"hrv_week": {40, 60}, "hrv_range_low": {40, 48}, "hrv_range_high": {52, 60}, "vo2_max": {43, 49}, "vo2_max_cycling": {46, 51},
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
