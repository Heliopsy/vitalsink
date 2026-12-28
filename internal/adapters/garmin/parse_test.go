package garmin

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/thereisnotime/vitalsink/internal/ingest"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func parsed(t *testing.T, kind, body string) ingest.Batch {
	t.Helper()
	b, err := parse(ingest.Message{Kind: kind, Body: []byte(body), ReceivedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestStamp(t *testing.T) {
	want := time.Date(2026, 8, 31, 22, 1, 18, 0, time.UTC)
	for _, in := range []string{`"2026-08-31 22:01:18"`, `"2026-08-31T22:01:18.0"`, `"2026-08-31T22:01:18Z"`,
		`"2026-09-01T00:01:18+02:00"`, `1788213678000`, `"1788213678000"`, `{"date":"2026-08-31T22:01:18.000+0000","localDate":"2026-09-01"}`} {
		var s stamp
		if err := json.Unmarshal([]byte(in), &s); err != nil || !s.Equal(want) {
			t.Errorf("%s: got %v, %v", in, s, err)
		}
	}
	for _, in := range []string{`null`, `"soon"`, `{}`, `true`, `-1`, `1e300`} {
		var s stamp
		if err := json.Unmarshal([]byte(in), &s); err != nil || !s.IsZero() {
			t.Errorf("%s: got %v, %v", in, s, err)
		}
	}
	var d calendarDay
	if err := json.Unmarshal([]byte(`{"date":"2026-09-01T00:00:00Z","localDate":"2026-08-31"}`), &d); err != nil || d != "2026-08-31" {
		t.Errorf("got %q, %v", d, err)
	}
}

func TestHeartRateOnTheDayTheClocksChange(t *testing.T) {
	b := parsed(t, kindHeartRate, `{"calendarDate":"2026-10-25","restingHeartRate":50,
		"startTimestampGMT":"2026-10-24T22:00:00.0","startTimestampLocal":"2026-10-25T00:00:00.0",
		"endTimestampGMT":"2026-10-25T23:00:00.0","endTimestampLocal":"2026-10-26T00:00:00.0",
		"heartRateValueDescriptors":[{"key":"heartrate","index":0},{"key":"timestamp","index":1}],
		"heartRateValues":[[60,1793000000000],["odd"],[0,1793000120000]]}`)
	if len(b.Readings) != 2 || b.Readings[0].OffsetMinutes != nil || b.Readings[0].Value != 60 {
		t.Errorf("got %+v", b.Readings)
	}
	if r := b.Readings[1]; r.Metric != "resting_heart_rate" || r.OffsetMinutes == nil || *r.OffsetMinutes != 120 {
		t.Errorf("got %+v", r)
	}
	if b.Unknown["heart rate row"] != 1 {
		t.Errorf("got %v", b.Unknown)
	}
}

func TestEmptyAnswers(t *testing.T) {
	for _, kind := range []string{kindHeartRate, kindDay, kindSleep, kindHRV, kindWeight} {
		for _, body := range []string{`{}`, `null`, `{"calendarDate":"2026-03-10"}`} {
			if b := parsed(t, kind, body); len(b.Readings)+len(b.Sessions)+len(b.Unknown) != 0 {
				t.Errorf("%s %s: got %+v", kind, body, b)
			}
		}
		_, err := parse(ingest.Message{Kind: kind, Body: []byte(`"72.5 kg"`)})
		if err == nil || err.Error() != "unexpected type at byte 9" {
			t.Errorf("%s: got %v", kind, err)
		}
	}
}

func TestNapsAndSingleHRV(t *testing.T) {
	b := parsed(t, kindSleep, `{"calendarDate":"2026-03-10","dailyNapDTOS":[{"napTimeSec":1500,"napEndTimeOffset":60,
		"napStartTimestampGMT":"2026-03-10T13:00:00.0","napEndTimestampGMT":"2026-03-10T13:30:00.0"},{}]}`)
	if len(b.Sessions) != 1 || b.Sessions[0].Activity != "nap" || string(b.Sessions[0].Details) != `{"totals":{"asleep_s":1500}}` || b.Unknown["nap without times"] != 1 {
		t.Errorf("got %+v", b)
	}
	b = parsed(t, kindHRV, `{"hrvSummary":{"calendarDate":"2026-03-10","lastNightAvg":44},"sleepEndTimestampGMT":"2026-03-10T06:00:00.0"}`)
	if len(b.Readings) != 1 || b.Readings[0].Value != 44 {
		t.Errorf("got %+v", b)
	}
}
