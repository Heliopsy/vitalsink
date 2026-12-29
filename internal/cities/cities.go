// Package cities names the city near a place without asking a server. That would tell it
// where a person was.
//
// The list has the cities with 15,000 people or more, without their districts, the largest
// first. It is made from cities15000 of https://www.geonames.org (CC BY 4.0), 2026-12-29.
package cities

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"math"
	"strconv"
	"strings"
	"sync"
)

//go:embed cities.tsv.gz
var packed []byte

// City is a place with its name in Latin letters, as on international maps.
type City struct {
	Name     string
	Lat, Lon float64
}

var all = sync.OnceValue(func() (out []City) {
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil
	}
	for lines := bufio.NewScanner(z); lines.Scan(); {
		f := strings.Split(lines.Text(), "\t")
		if len(f) != 3 {
			continue
		}
		lat, err1 := strconv.ParseFloat(f[1], 64)
		lon, err2 := strconv.ParseFloat(f[2], 64)
		if err1 == nil && err2 == nil {
			out = append(out, City{f[0], lat, lon})
		}
	}
	return out
})

const degree = 111.32 // km

// Nearest returns the city that is closest, and how many km away it is.
func Nearest(lat, lon float64) (City, float64) {
	best, least := City{}, math.Inf(1)
	narrow := math.Cos(lat * math.Pi / 180)
	for _, c := range all() {
		if d := math.Hypot((c.Lat-lat)*degree, math.Remainder(c.Lon-lon, 360)*degree*narrow); d < least {
			best, least = c, d
		}
	}
	return best, least
}

// Within returns the largest cities between two corners.
func Within(south, west, north, east float64, most int) (out []City) {
	for _, c := range all() {
		if len(out) < most && c.Lat >= south && c.Lat <= north && c.Lon >= west && c.Lon <= east {
			out = append(out, c)
		}
	}
	return out
}
