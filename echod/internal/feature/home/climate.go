package home

import (
	"context"
	"log/slog"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/lib/openmeteo"
)

// The temperature against the past years, for the character's temperature page: the last days' highs
// and lows, and the same weeks of the years before as normals (openmeteo.Normals). Only with the
// device's own place, since that is where Open-Meteo is asked about.

const (
	// ClimatePast is how many days before today the page shows, and ClimateAhead how many after.
	ClimatePast  = 10
	ClimateAhead = 10
	// climateRecentEvery is how often the last days are asked for again; the past years are asked for
	// once a day.
	climateRecentEvery = 3 * time.Hour
)

// Climate is what the temperature page draws.
type Climate struct {
	Recent  []openmeteo.DayTemp // oldest first, today last
	Normals []openmeteo.Normal  // from ClimatePast days ago to ClimateAhead days ahead
	Now     float64             // the temperature now, when HasNow
	HasNow  bool
}

type climateState struct {
	recent     []openmeteo.DayTemp
	recentAt   time.Time
	normals    []openmeteo.Normal
	normalsDay string // the day the normals were made for
	place      config.Place
}

// refreshClimate asks for what is due: the last days every climateRecentEvery, the past years once a
// day or when the place has changed.
func (f *Feature) refreshClimate(p config.Place, fahrenheit bool) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	f.mu.Lock()
	moved := f.climate.place != p
	if moved {
		f.climate = climateState{place: p}
	}
	recentDue := now.Sub(f.climate.recentAt) >= climateRecentEvery
	normalsDue := f.climate.normalsDay != today.Format("2006-01-02")
	f.mu.Unlock()
	if !recentDue && !normalsDue {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if recentDue {
		recent, err := openmeteo.Recent(ctx, p.Lat, p.Lon, fahrenheit, ClimatePast)
		if err != nil {
			slog.Warn("home: the last days' temperatures", "err", err)
		} else {
			f.mu.Lock()
			f.climate.recent, f.climate.recentAt = recent, now
			f.mu.Unlock()
		}
	}
	if normalsDue {
		from, to := today.AddDate(0, 0, -ClimatePast), today.AddDate(0, 0, ClimateAhead)
		a, b := openmeteo.ArchiveSpan(from, to)
		past, err := openmeteo.Archive(ctx, p.Lat, p.Lon, fahrenheit, a, b)
		if err != nil {
			slog.Warn("home: the past years' temperatures", "err", err)
		} else {
			var days []time.Time
			for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
				days = append(days, d)
			}
			normals := openmeteo.Normals(past, days)
			f.mu.Lock()
			f.climate.normals, f.climate.normalsDay = normals, today.Format("2006-01-02")
			f.mu.Unlock()
			slog.Info("home: normals made", "days", len(normals), "from", a.Format("2006-01-02"), "to", b.Format("2006-01-02"))
		}
	}
	f.Changed.Emit(struct{}{})
}

// Climate is the temperature page's figures as last fetched; false until there are some.
func (f *Feature) Climate() (Climate, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := Climate{Recent: f.climate.recent, Normals: f.climate.normals}
	if !f.ownAt.IsZero() && time.Since(f.ownAt) <= ownStale {
		c.Now, c.HasNow = f.own.Temp, true
	}
	return c, len(c.Recent) > 0 || len(c.Normals) > 0
}
