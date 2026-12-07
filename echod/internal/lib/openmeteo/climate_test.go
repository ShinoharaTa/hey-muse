package openmeteo

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The archive is asked for the span the normals need, and a day not measured yet is left out.
func TestArchiveReadsTheAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("start_date") != "2021-11-27" || q.Get("end_date") != "2025-12-22" || q.Get("daily") != "temperature_2m_max,temperature_2m_min" {
			t.Errorf("asked %v", q)
		}
		_, _ = w.Write([]byte(`{"daily":{"time":["2021-11-27","2021-11-28"],"temperature_2m_max":[14.2,null],"temperature_2m_min":[3.1,null]}}`))
	}))
	defer srv.Close()
	old := archiveURL
	archiveURL = srv.URL
	defer func() { archiveURL = old }()
	from, to := ArchiveSpan(time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local), time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local))
	days, err := Archive(context.Background(), 35.9, 139.6, false, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 1 || days[0].High != 14.2 || days[0].Low != 3.1 || days[0].When.Day() != 27 {
		t.Fatalf("days %+v", days)
	}
}

func TestRecentAsksForThePastDays(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("past_days") != "10" || q.Get("forecast_days") != "1" {
			t.Errorf("asked %v", q)
		}
		_, _ = w.Write([]byte(`{"daily":{"time":["2026-12-07","2026-12-08"],"temperature_2m_max":[13.1,15],"temperature_2m_min":[11.6,9]}}`))
	}))
	defer srv.Close()
	old := forecastURL
	forecastURL = srv.URL
	defer func() { forecastURL = old }()
	days, err := Recent(context.Background(), 35.9, 139.6, false, 10)
	if err != nil || len(days) != 2 || days[1].High != 15 {
		t.Fatalf("days %+v err %v", days, err)
	}
}

// Each year's figure is the mean of the days around the date; the normal is the mean and range of the
// years, and a day with too few years is left out.
func TestNormalsAreMeansOfTheYears(t *testing.T) {
	day := time.Date(2026, 12, 8, 0, 0, 0, 0, time.Local)
	var past []DayTemp
	for y := 1; y <= NormalYears; y++ {
		center := day.AddDate(-y, 0, 0)
		for k := -NormalHalf; k <= NormalHalf; k++ {
			// Each year a degree warmer than the one before it; the days around the date average out.
			past = append(past, DayTemp{When: center.AddDate(0, 0, k), High: 10 + float64(5-y) + float64(k), Low: float64(5 - y)})
		}
	}
	ns := Normals(past, []time.Time{day, day.AddDate(0, 0, 30)})
	if len(ns) != 1 {
		t.Fatalf("%d normals, want one: the other day has no years", len(ns))
	}
	n := ns[0]
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	if !near(n.High.Mean, 12) || !near(n.High.Min, 10) || !near(n.High.Max, 14) || !near(n.Low.Mean, 2) {
		t.Errorf("normal %+v", n)
	}
}
