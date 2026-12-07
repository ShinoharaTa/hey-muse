package openmeteo

import (
	"context"
	"errors"
	"math"
	"net/url"
	"strconv"
	"time"
)

// What the temperature is doing against the same weeks of the past years: the days just gone from the
// forecast API (past_days), and the past years from the historical weather API (archive-api), which
// is a few days behind and so is only asked for the years before this one.

var archiveURL = "https://archive-api.open-meteo.com/v1/archive"

// DayTemp is one day's highest and lowest temperature.
type DayTemp struct {
	When      time.Time // midnight, local
	High, Low float64
}

// Recent is the last past days and today, oldest first: today's as forecast, the rest as measured.
func Recent(ctx context.Context, lat, lon float64, fahrenheit bool, past int) ([]DayTemp, error) {
	q := tempQuery(lat, lon, fahrenheit)
	q.Set("timezone", "auto")
	q.Set("past_days", strconv.Itoa(past))
	q.Set("forecast_days", "1")
	return dayTemps(ctx, forecastURL, q)
}

// Archive is the days from from to to, both included, from the historical weather API.
func Archive(ctx context.Context, lat, lon float64, fahrenheit bool, from, to time.Time) ([]DayTemp, error) {
	q := tempQuery(lat, lon, fahrenheit)
	q.Set("timezone", "auto")
	q.Set("start_date", from.Format("2006-01-02"))
	q.Set("end_date", to.Format("2006-01-02"))
	return dayTemps(ctx, archiveURL, q)
}

func tempQuery(lat, lon float64, fahrenheit bool) url.Values {
	unit := "celsius"
	if fahrenheit {
		unit = "fahrenheit"
	}
	return url.Values{
		"latitude":         {strconv.FormatFloat(lat, 'f', 4, 64)},
		"longitude":        {strconv.FormatFloat(lon, 'f', 4, 64)},
		"daily":            {"temperature_2m_max,temperature_2m_min"},
		"temperature_unit": {unit},
	}
}

func dayTemps(ctx context.Context, base string, q url.Values) ([]DayTemp, error) {
	var out struct {
		Daily struct {
			Time []string   `json:"time"`
			Max  []*float64 `json:"temperature_2m_max"`
			Min  []*float64 `json:"temperature_2m_min"`
		} `json:"daily"`
	}
	if err := get(ctx, base, q, &out); err != nil {
		return nil, err
	}
	d := out.Daily
	var ds []DayTemp
	for i, t := range d.Time {
		if i >= len(d.Max) || i >= len(d.Min) || d.Max[i] == nil || d.Min[i] == nil {
			continue // a day not measured yet
		}
		when, err := time.ParseInLocation("2006-01-02", t, time.Local)
		if err != nil {
			continue
		}
		ds = append(ds, DayTemp{When: when, High: *d.Max[i], Low: *d.Min[i]})
	}
	if len(ds) == 0 {
		return nil, errors.New("openmeteo: no temperatures")
	}
	return ds, nil
}

// Spread is one figure over the years: their mean, and the lowest and highest of them.
type Spread struct{ Mean, Min, Max float64 }

// Normal is a day of the year as the past years had it: the highs' and the lows' spread.
type Normal struct {
	When      time.Time
	High, Low Spread
}

// NormalYears is how many past years make a normal, and NormalHalf how many days either side of the
// date each year's figure is the mean of, so one odd day does not make the line jump.
const (
	NormalYears = 5
	NormalHalf  = 3
)

// Normals is each of days as the NormalYears years before it had it, from past: for each year the mean
// of the NormalHalf days either side, and over the years their mean and range. A day with fewer than
// three years to go on is left out.
func Normals(past []DayTemp, days []time.Time) []Normal {
	byDay := make(map[string]DayTemp, len(past))
	for _, d := range past {
		byDay[d.When.Format("2006-01-02")] = d
	}
	var out []Normal
	for _, day := range days {
		var highs, lows []float64
		for y := 1; y <= NormalYears; y++ {
			center := day.AddDate(-y, 0, 0)
			var hs, ls float64
			n := 0
			for k := -NormalHalf; k <= NormalHalf; k++ {
				if d, ok := byDay[center.AddDate(0, 0, k).Format("2006-01-02")]; ok {
					hs, ls, n = hs+d.High, ls+d.Low, n+1
				}
			}
			if n > NormalHalf {
				highs, lows = append(highs, hs/float64(n)), append(lows, ls/float64(n))
			}
		}
		if len(highs) < 3 {
			continue
		}
		out = append(out, Normal{When: day, High: spread(highs), Low: spread(lows)})
	}
	return out
}

func spread(v []float64) Spread {
	s := Spread{Min: math.Inf(1), Max: math.Inf(-1)}
	for _, x := range v {
		s.Mean += x
		s.Min, s.Max = math.Min(s.Min, x), math.Max(s.Max, x)
	}
	s.Mean /= float64(len(v))
	return s
}

// ArchiveSpan is the days Archive has to be asked for to make the normals of days from to to.
func ArchiveSpan(from, to time.Time) (time.Time, time.Time) {
	return from.AddDate(-NormalYears, 0, -NormalHalf-1), to.AddDate(-1, 0, NormalHalf+1)
}
