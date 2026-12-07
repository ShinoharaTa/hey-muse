//go:build !dot && !spot

package display

import (
	"context"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/lib/openmeteo"
)

// testClimate is ten days just gone, a warm spell in them, against normals cooling towards winter.
func testClimate(today time.Time) home.Climate {
	var c home.Climate
	for i := -home.ClimatePast; i <= 0; i++ {
		d := today.AddDate(0, 0, i)
		c.Recent = append(c.Recent, openmeteo.DayTemp{When: d, High: 15 + 5*math.Sin(float64(i)/2), Low: 6 + 4*math.Cos(float64(i)/3)})
	}
	for i := -home.ClimatePast; i <= home.ClimateAhead; i++ {
		d := today.AddDate(0, 0, i)
		h, l := 15-float64(i)*0.2, 3-float64(i)*0.12
		c.Normals = append(c.Normals, openmeteo.Normal{When: d,
			High: openmeteo.Spread{Mean: h, Min: h - 3, Max: h + 2.5}, Low: openmeteo.Spread{Mean: l, Min: l - 3, Max: l + 2}})
	}
	c.Now, c.HasNow = 12.0, true
	return c
}

func TestTempScaleCoversWhatIsShown(t *testing.T) {
	today := time.Date(2026, 12, 8, 0, 0, 0, 0, time.Local)
	lo, hi, step := tempScale(testClimate(today))
	if lo > -2 || hi < 20 || step != 5 || math.Mod(lo, step) != 0 {
		t.Errorf("scale %v..%v by %v", lo, hi, step)
	}
	if got := tempDiff(-0.04); got != "平年比 +0.0°" {
		t.Errorf("a near-zero difference is %q", got)
	}
	if got := tempDiff(-2.14); got != "平年比 −2.1°" {
		t.Errorf("a negative difference is %q", got)
	}
}

// TestCharaTempDraws draws the temperature page, and one with nothing fetched yet. With CLIMATE_LAT and
// CLIMATE_LON it draws one more from Open-Meteo's real figures. SHOW_PREVIEW names a directory for the
// PNGs.
func TestCharaTempDraws(t *testing.T) {
	pinCharaView(t, charaView{})
	now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.Local)
	pinCharaPage(t, pageTemp, now)
	c := testChara()
	today := time.Date(2026, 12, 8, 0, 0, 0, 0, time.Local)
	scenes := map[string]scene{
		"temp":       {now: now, phase: "idle", chara: c, weatherPlace: "Saitama, Japan", climate: testClimate(today), hasClimate: true},
		"temp-empty": {now: now, phase: "idle", chara: c},
	}
	if lat, err := strconv.ParseFloat(os.Getenv("CLIMATE_LAT"), 64); err == nil {
		lon, _ := strconv.ParseFloat(os.Getenv("CLIMATE_LON"), 64)
		live := time.Now()
		day := time.Date(live.Year(), live.Month(), live.Day(), 0, 0, 0, 0, time.Local)
		ctx := context.Background()
		recent, err := openmeteo.Recent(ctx, lat, lon, false, home.ClimatePast)
		if err != nil {
			t.Fatal(err)
		}
		from, to := day.AddDate(0, 0, -home.ClimatePast), day.AddDate(0, 0, home.ClimateAhead)
		a, b := openmeteo.ArchiveSpan(from, to)
		past, err := openmeteo.Archive(ctx, lat, lon, false, a, b)
		if err != nil {
			t.Fatal(err)
		}
		var days []time.Time
		for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
			days = append(days, d)
		}
		cl := home.Climate{Recent: recent, Normals: openmeteo.Normals(past, days)}
		t.Logf("%d recent days, %d normals", len(cl.Recent), len(cl.Normals))
		scenes["temp-live"] = scene{now: live, phase: "idle", chara: c, weatherPlace: "Saitama, Japan", climate: cl, hasClimate: true}
	}
	dir := os.Getenv("SHOW_PREVIEW")
	for name, s := range scenes {
		pinCharaPage(t, pageTemp, s.now)
		img := image.NewRGBA(image.Rect(0, 0, showWide, showHigh))
		r := newRenderer(img)
		r.draw(s)
		var acts []string
		for _, z := range r.homeZones {
			acts = append(acts, z.action)
		}
		if len(acts) != 2 || acts[1] != "weather" {
			t.Errorf("%s: zones %v, want the character and the chart", name, acts)
		}
		if dir != "" {
			f, _ := os.Create(filepath.Join(dir, name+".png"))
			png.Encode(f, img)
			f.Close()
		}
	}
}
