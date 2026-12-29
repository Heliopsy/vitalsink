package cities

import "testing"

// spec: web-app/Map of all routes
func TestCities(t *testing.T) {
	for _, c := range []struct {
		lat, lon float64
		want     string
	}{{52.51, 13.38, "Berlin"}, {-41.29, 174.78, "Wellington"}, {40.71, -74.0, "New York City"}} {
		if got, far := Nearest(c.lat, c.lon); got.Name != c.want || far > 10 {
			t.Errorf("%v %v: %s, %.0f km", c.lat, c.lon, got.Name, far)
		}
	}
	if got := Within(47, 5, 55, 15, 1); len(got) != 1 || got[0].Name != "Berlin" {
		t.Errorf("largest: %v", got)
	}
}
