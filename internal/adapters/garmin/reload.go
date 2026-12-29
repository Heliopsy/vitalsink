package garmin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/heliopsy/vitalsink/internal/ingest"
)

// How long to look for days that Garmin is bringing back, after the last one that came.
var (
	reloadPatience = 10 * time.Minute
	reloadPause    = 30 * time.Second
)

// Reloaded counts the days of a Reload.
type Reloaded struct {
	Had   int // had their detail already
	Asked int // Garmin accepted the request
	Came  int // of those asked, the detail arrived and is stored
}

// Reload asks Garmin to bring back the pulse over the day. Garmin puts the detail of older days
// away and then answers with the resting pulse only. Days that have their detail are left alone,
// so a run that was stopped can simply be started again.
//
// Garmin does not document this request for personal keys, so a refusal ends the run.
func (s *Service) Reload(ctx context.Context, tenant string, first, last time.Time) (r Reloaded, err error) {
	a, err := s.load(ctx, tenant)
	if err != nil {
		return r, err
	}
	var waiting []string
	for day := last; !day.Before(first); day = day.AddDate(0, 0, -1) {
		d := day.Format(time.DateOnly)
		has, err := s.pulseOver(ctx, a, d)
		if err != nil {
			return r, err
		}
		if has {
			r.Had++
			continue
		}
		_, missing, err := s.client.request(ctx, http.MethodPost, a.tenant, a.key, "/wellness-service/wellness/epoch/request/"+d, nil)
		if missing {
			err = &failure{code: "http_404", status: http.StatusNotFound}
		}
		if f, ok := errors.AsType[*failure](err); ok {
			return r, fmt.Errorf("garmin did not accept the request to reload: %w", f)
		}
		if err != nil {
			return r, err
		}
		r.Asked++
		waiting = append(waiting, d)
	}
	for until := time.Now().Add(reloadPatience); len(waiting) > 0 && time.Now().Before(until); {
		select {
		case <-time.After(reloadPause):
		case <-ctx.Done():
			return r, ctx.Err()
		}
		var still []string
		for _, d := range waiting {
			has, err := s.pulseOver(ctx, a, d)
			if err != nil {
				return r, err
			}
			if !has {
				still = append(still, d)
				continue
			}
			r.Came++
			until = time.Now().Add(reloadPatience)
		}
		waiting = still
	}
	return r, nil
}

// pulseOver fetches and stores the pulse of a day, and tells whether it has more than the
// resting pulse.
func (s *Service) pulseOver(ctx context.Context, a account, day string) (bool, error) {
	body, err := s.client.get(ctx, a.tenant, a.key, "/wellness-service/wellness/dailyHeartRate", url.Values{"date": {day}})
	if err != nil || body == nil {
		return false, err
	}
	if err := s.receive(ctx, a.tenant, &outcome{}, kindHeartRate, day, body); err != nil {
		return false, err
	}
	b, err := parse(ingest.Message{Kind: kindHeartRate, Body: body})
	if err != nil {
		return false, nil //nolint:nilerr // stored as it came, like everywhere else
	}
	for _, v := range b.Readings {
		if v.Metric == "heart_rate" {
			return true, nil
		}
	}
	return false, nil
}
