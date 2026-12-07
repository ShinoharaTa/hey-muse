//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"golang.org/x/image/vector"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/lib/openmeteo"
)

// The character's temperature page (pageTemp): the last days' highs and lows against the same weeks of
// the past five years, their mean as a dashed line and their range as a band, and the temperature now
// as a dot on today, in the left column as on the clock layout.

// tempInk is the page's colors, made to be read on the dark glass. The see-through ones are NRGBA:
// color.RGBA is premultiplied, so a pale color with little alpha is not one.
var tempInk = struct {
	high, low                            color.RGBA
	highBand, lowBand, highMean, lowMean color.NRGBA
	today, grid                          color.NRGBA
}{
	high: color.RGBA{242, 112, 112, 255}, low: color.RGBA{102, 166, 245, 255},
	highBand: color.NRGBA{242, 112, 112, 64}, lowBand: color.NRGBA{102, 166, 245, 64},
	highMean: color.NRGBA{248, 160, 160, 230}, lowMean: color.NRGBA{150, 192, 248, 230},
	today: color.NRGBA{255, 255, 255, 70}, grid: color.NRGBA{255, 255, 255, 30},
}

// pt is a point on the page, in the screen's pixels.
type pt struct{ x, y float64 }

// tempPlot is where the chart is drawn and how a day and a temperature map onto it.
type tempPlot struct {
	box          image.Rectangle // the plot area, in the screen's pixels
	first        time.Time       // the leftmost day
	days         int             // from the leftmost day to the rightmost
	lo, hi, step float64         // the temperatures at the bottom and the top, and between the grid lines
}

func (p tempPlot) at(day time.Time, temp float64) pt {
	i := math.Round(day.Sub(p.first).Hours() / 24)
	x := float64(p.box.Min.X) + i*float64(p.box.Dx())/float64(p.days)
	y := float64(p.box.Max.Y) - (temp-p.lo)/(p.hi-p.lo)*float64(p.box.Dy())
	return pt{x, y}
}

// tempScale is the temperatures the chart runs between, on grid lines step apart, from what it shows.
func tempScale(c home.Climate) (lo, hi, step float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	see := func(v float64) { lo, hi = math.Min(lo, v), math.Max(hi, v) }
	for _, d := range c.Recent {
		see(d.High)
		see(d.Low)
	}
	for _, n := range c.Normals {
		see(n.High.Max)
		see(n.Low.Min)
	}
	if c.HasNow {
		see(c.Now)
	}
	if math.IsInf(lo, 0) {
		return 0, 20, 5
	}
	step = 5
	if hi-lo > 30 {
		step = 10
	}
	lo, hi = math.Floor(lo/step)*step, math.Ceil(hi/step)*step
	if hi-lo < 2*step {
		hi = lo + 2*step
	}
	return lo, hi, step
}

// smooth is pts through a Catmull-Rom curve, n points to each step, so the lines bend as weather does
// rather than zigzag.
func smooth(pts []pt, n int) []pt {
	if len(pts) < 3 {
		return pts
	}
	out := make([]pt, 0, (len(pts)-1)*n+1)
	for i := 0; i < len(pts)-1; i++ {
		p0, p1, p2, p3 := pts[max(i-1, 0)], pts[i], pts[i+1], pts[min(i+2, len(pts)-1)]
		for k := range n {
			t := float64(k) / float64(n)
			t2, t3 := t*t, t*t*t
			f := func(a, b, c, d float64) float64 {
				return 0.5 * (2*b + (-a+c)*t + (2*a-5*b+4*c-d)*t2 + (-a+3*b-3*c+d)*t3)
			}
			out = append(out, pt{f(p0.x, p1.x, p2.x, p3.x), f(p0.y, p1.y, p2.y, p3.y)})
		}
	}
	return append(out, pts[len(pts)-1])
}

// polyline draws pts as a line thick wide, dashed dash on and dash off when dash is not 0.
func (r *renderer) polyline(pts []pt, thick, dash float64, c color.Color) {
	if len(pts) < 2 {
		return
	}
	box := r.dst.Bounds()
	r.fillShape(box, c, func(z *vector.Rasterizer, _, _ float32) {
		ox, oy := float64(box.Min.X), float64(box.Min.Y)
		run := 0.0
		for i := 0; i < len(pts)-1; i++ {
			a, b := pts[i], pts[i+1]
			dx, dy := b.x-a.x, b.y-a.y
			l := math.Hypot(dx, dy)
			if l == 0 {
				continue
			}
			// Each step a quad, a little longer than the step so the joints close.
			nx, ny := -dy/l*thick/2, dx/l*thick/2
			ex, ey := dx/l*thick/4, dy/l*thick/4
			on := dash == 0 || math.Mod(run, 2*dash) < dash
			run += l
			if !on {
				continue
			}
			z.MoveTo(float32(a.x-ex+nx-ox), float32(a.y-ey+ny-oy))
			z.LineTo(float32(b.x+ex+nx-ox), float32(b.y+ey+ny-oy))
			z.LineTo(float32(b.x+ex-nx-ox), float32(b.y+ey-ny-oy))
			z.LineTo(float32(a.x-ex-nx-ox), float32(a.y-ey-ny-oy))
			z.ClosePath()
		}
	})
}

// band fills between top and bottom, which run the same way.
func (r *renderer) band(top, bottom []pt, c color.Color) {
	if len(top) < 2 || len(bottom) < 2 {
		return
	}
	box := r.dst.Bounds()
	r.fillShape(box, c, func(z *vector.Rasterizer, _, _ float32) {
		ox, oy := float64(box.Min.X), float64(box.Min.Y)
		z.MoveTo(float32(top[0].x-ox), float32(top[0].y-oy))
		for _, p := range top[1:] {
			z.LineTo(float32(p.x-ox), float32(p.y-oy))
		}
		for i := len(bottom) - 1; i >= 0; i-- {
			z.LineTo(float32(bottom[i].x-ox), float32(bottom[i].y-oy))
		}
	})
}

// dot is a filled circle at p, rad across.
func (r *renderer) dot(p pt, rad float64, c color.RGBA) {
	b := image.Rect(int(p.x-rad), int(p.y-rad), int(math.Ceil(p.x+rad)), int(math.Ceil(p.y+rad)))
	r.roundFill(b, rad, c, c)
}

// tempDiff is a difference from the normal as the page says it: "平年比 +2.1°".
func tempDiff(v float64) string {
	v = math.Round(v*10)/10 + 0
	sign := "+"
	if v < 0 {
		sign = "−"
	}
	return fmt.Sprintf("平年比 %s%.1f°", sign, math.Abs(v))
}

// todayOf is today's figures: its high and low so far and as forecast, and its normal.
func todayOf(c home.Climate, now time.Time) (day openmeteo.DayTemp, okDay bool, normal openmeteo.Normal, okNormal bool) {
	for _, d := range c.Recent {
		if sameDay(d.When, now) {
			day, okDay = d, true
		}
	}
	for _, n := range c.Normals {
		if sameDay(n.When, now) {
			normal, okNormal = n, true
		}
	}
	return
}

// drawCharaTemp is the temperature page's furniture. A tap on the chart opens the forecast page.
func (r *renderer) drawCharaTemp(s scene, rect func(x, y, w, h int) image.Rectangle,
	text func(size int, bold bool, v string, x, y int, c color.RGBA)) []homeZone {
	ink, muted := charaInk.text, charaInk.muted
	text(26, true, "気温", 36, 52, ink)
	if place := charaPlace(s.chara, s.weatherPlace); place != "" {
		text(18, false, place, 36+r.unscale(r.width(r.styleFace(true, 26), "気温"))+12, 51, muted)
	}
	r.rightText(r.styleFace(true, 26), s.now.Format("15:04"), r.s(466), r.s(52), ink)

	b := rect(36, 68, 430, 334)
	r.glassTile(b, 16)
	// Darker than the other tiles: thin lines and pale bands are lost against the room behind.
	r.roundRect(b, r.s(16), color.NRGBA{16, 18, 26, 150})
	zones := []homeZone{{b, "weather"}}
	c, ok := s.climate, s.hasClimate
	if !ok {
		line := "気温を取得中"
		if !config.Get().Home.Place.Set() {
			line = "端末の天気の場所が未設定です"
		}
		text(20, false, line, 56, 104, ink)
		return zones
	}

	// The summary: today's high and low against their normals, and now.
	day, okDay, normal, okNormal := todayOf(c, s.now)
	x := 56
	if okDay {
		for _, v := range []struct {
			label    string
			temp, to float64
			col      color.RGBA
		}{{"最高", day.High, normal.High.Mean, tempInk.high}, {"最低", day.Low, normal.Low.Mean, tempInk.low}} {
			text(15, false, v.label, x, 98, muted)
			t := fmt.Sprintf("%.0f°", math.Round(v.temp)+0)
			text(22, true, t, x+34, 100, v.col)
			if okNormal {
				text(14, false, tempDiff(v.temp-v.to), x+34+r.unscale(r.width(r.styleFace(true, 22), t))+6, 99, muted)
			}
			x += 150
		}
	}
	if c.HasNow {
		r.rightText(r.styleFace(true, 22), fmt.Sprintf("いま %.1f°", c.Now), r.s(450), r.s(100), ink)
	}

	// The legend.
	ly := 122
	lf := r.styleFace(false, 13)
	lx := 56
	legend := func(label string, mark func(x0, x1, y float64)) {
		mark(float64(r.s(lx)), float64(r.s(lx+18)), float64(r.s(ly-5)))
		r.shadowText(lf, label, r.s(lx+24), r.s(ly), muted)
		lx += 24 + r.unscale(r.width(lf, label)) + 14
	}
	th := float64(r.s(3))
	legend("最高", func(x0, x1, y float64) { r.polyline([]pt{{x0, y}, {x1, y}}, th, 0, tempInk.high) })
	legend("最低", func(x0, x1, y float64) { r.polyline([]pt{{x0, y}, {x1, y}}, th, 0, tempInk.low) })
	legend("5年平均", func(x0, x1, y float64) {
		r.polyline([]pt{{x0, y}, {x1, y}}, float64(r.s(2)), float64(r.s(4)), tempInk.highMean)
	})
	legend("5年の幅", func(x0, x1, y float64) {
		r.band([]pt{{x0, y - th*1.5}, {x1, y - th*1.5}}, []pt{{x0, y + th*1.5}, {x1, y + th*1.5}}, tempInk.highBand)
	})

	// The chart: the grid and its scale, the bands, the means, the days just gone, and now.
	today := time.Date(s.now.Year(), s.now.Month(), s.now.Day(), 0, 0, 0, 0, s.now.Location())
	lo, hi, step := tempScale(c)
	p := tempPlot{box: rect(84, 140, 366, 226), first: today.AddDate(0, 0, -home.ClimatePast),
		days: home.ClimatePast + home.ClimateAhead, lo: lo, hi: hi, step: step}
	sf := r.styleFace(false, 13)
	for v := lo; v <= hi+0.01; v += step {
		y := p.at(today, v).y
		r.fillRect(image.Rect(p.box.Min.X, int(y), p.box.Max.X, int(y)+1), tempInk.grid)
		r.rightText(sf, fmt.Sprintf("%.0f", v+0), p.box.Min.X-r.s(8), int(y)+r.s(5), muted)
	}
	for i := 0; i <= p.days; i += 5 {
		d := p.first.AddDate(0, 0, i)
		x := p.at(d, lo).x
		label := fmt.Sprintf("%d/%d", d.Month(), d.Day())
		r.shadowText(sf, label, int(x)-r.width(sf, label)/2, p.box.Max.Y+r.s(20), muted)
	}
	tx := p.at(today, lo).x
	r.fillRect(image.Rect(int(tx), p.box.Min.Y, int(tx)+r.s(2), p.box.Max.Y), tempInk.today)

	var hMax, hMin, lMax, lMin, hMean, lMean []pt
	for _, nm := range c.Normals {
		hMax, hMin = append(hMax, p.at(nm.When, nm.High.Max)), append(hMin, p.at(nm.When, nm.High.Min))
		lMax, lMin = append(lMax, p.at(nm.When, nm.Low.Max)), append(lMin, p.at(nm.When, nm.Low.Min))
		hMean, lMean = append(hMean, p.at(nm.When, nm.High.Mean)), append(lMean, p.at(nm.When, nm.Low.Mean))
	}
	const k = 8
	r.band(smooth(hMax, k), smooth(hMin, k), tempInk.highBand)
	r.band(smooth(lMax, k), smooth(lMin, k), tempInk.lowBand)
	r.polyline(smooth(hMean, k), float64(r.s(2)), float64(r.s(5)), tempInk.highMean)
	r.polyline(smooth(lMean, k), float64(r.s(2)), float64(r.s(5)), tempInk.lowMean)

	var highs, lows []pt
	for _, d := range c.Recent {
		if d.When.Before(p.first) {
			continue
		}
		highs, lows = append(highs, p.at(d.When, d.High)), append(lows, p.at(d.When, d.Low))
	}
	r.polyline(smooth(highs, k), th, 0, tempInk.high)
	r.polyline(smooth(lows, k), th, 0, tempInk.low)
	if okDay {
		r.dot(p.at(today, day.High), float64(r.s(5)), tempInk.high)
		r.dot(p.at(today, day.Low), float64(r.s(5)), tempInk.low)
	}
	if c.HasNow {
		at := p.at(today, c.Now)
		r.dot(at, float64(r.s(7)), color.RGBA{255, 255, 255, 255})
		r.dot(at, float64(r.s(4)), color.RGBA{30, 34, 44, 255})
	}
	return zones
}

// climateKey is what of the temperature page's figures changes its picture.
func climateKey(s scene) string {
	if !s.hasClimate {
		return ""
	}
	c := s.climate
	k := fmt.Sprintf("|%d|%d|%v%.1f", len(c.Recent), len(c.Normals), c.HasNow, c.Now)
	if n := len(c.Recent); n > 0 {
		k += fmt.Sprintf("|%.1f|%.1f", c.Recent[n-1].High, c.Recent[n-1].Low)
	}
	if len(c.Normals) > 0 {
		k += c.Normals[0].When.Format("0102")
	}
	return k
}
