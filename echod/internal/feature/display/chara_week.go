//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// The character's week page (pageWeek): what is on the calendar from today for a week, a day at a time,
// in the left column as on the clock layout, so the character stays in its room at the right.

// weekDays is how many days the page covers, today first.
const weekDays = 7

// charaWeekDay is one day of the week page and its events, all-day ones first.
type charaWeekDay struct {
	day    time.Time
	events []hass.Event
}

// charaWeek is the week page's calendar: calendar false with none chosen for the device, loaded false
// while a month of it is still being read. Days with nothing on are left out.
type charaWeek struct {
	calendar, loaded bool
	days             []charaWeekDay
}

// weekNow reads the calendar from today for weekDays days, from what is kept (it never waits).
func weekNow(now time.Time) charaWeek {
	h := home.Get()
	if len(h.CalendarSources()) == 0 {
		return charaWeek{}
	}
	w := charaWeek{calendar: true, loaded: true}
	var all [][]hass.Event
	for i := range weekDays {
		events, ok := h.EventsOn(now.AddDate(0, 0, i))
		w.loaded = w.loaded && ok
		all = append(all, events)
	}
	w.days = weekOf(all, now)
	return w
}

// weekOf sorts the events read for each day from today: over ones of today left out, one running over
// several days shown on the first of them only, all-day ones first and the rest by their start.
func weekOf(all [][]hass.Event, now time.Time) []charaWeekDay {
	var seen []hass.Event
	var out []charaWeekDay
	for i, events := range all {
		day := time.Date(now.Year(), now.Month(), now.Day()+i, 0, 0, 0, 0, now.Location())
		var keep []hass.Event
		for _, e := range events {
			if i == 0 && !e.End.After(now) && !(e.AllDay && sameDay(e.Start, now)) {
				continue
			}
			if slices.ContainsFunc(seen, func(o hass.Event) bool {
				return o.Summary == e.Summary && o.Start.Equal(e.Start) && o.Calendar == e.Calendar
			}) {
				continue
			}
			seen = append(seen, e)
			keep = append(keep, e)
		}
		if len(keep) == 0 {
			continue
		}
		slices.SortStableFunc(keep, func(a, b hass.Event) int {
			if a.AllDay != b.AllDay {
				if a.AllDay {
					return -1
				}
				return 1
			}
			return a.Start.Compare(b.Start)
		})
		out = append(out, charaWeekDay{day: day, events: keep})
	}
	return out
}

// weekDayHead is a day's heading: "12/8（月）", with 今日 or 明日 after it.
func weekDayHead(day, now time.Time) string {
	head := fmt.Sprintf("%d/%d（%s）", day.Month(), day.Day(), []string{"日", "月", "火", "水", "木", "金", "土"}[day.Weekday()])
	switch {
	case sameDay(day, now):
		head += " 今日"
	case sameDay(day, now.AddDate(0, 0, 1)):
		head += " 明日"
	}
	return head
}

// weekWhen is an event's time on the week page: "10:00", "終日", or "〜17:00" for one under way.
func weekWhen(e hass.Event, now time.Time) string {
	switch {
	case e.AllDay:
		return "終日"
	case !e.Start.After(now) && e.End.After(now):
		return "〜" + e.End.Format("15:04")
	}
	return e.Start.Format("15:04")
}

// Lines of the week page's list, in the Show 5's pixels.
const (
	weekTop    = 100 // the first line's baseline
	weekLine   = 27  // from one line to the next
	weekBottom = 392 // no line's baseline below this
)

// drawCharaWeek is the week page's furniture: the heading with the time, the list, and the pill. A tap
// on the list opens the calendar's month.
func (r *renderer) drawCharaWeek(s scene, rect func(x, y, w, h int) image.Rectangle,
	text func(size int, bold bool, v string, x, y int, c color.RGBA)) []homeZone {
	ink, muted := charaInk.text, charaInk.muted
	text(26, true, "これから1週間の予定", 36, 52, ink)
	r.rightText(r.styleFace(true, 26), s.now.Format("15:04"), r.s(466), r.s(52), ink)

	b := rect(36, 68, 430, 334)
	r.glassTile(b, 16)
	// Darker than the clock's tiles: a full list is hard to read against the room behind.
	r.roundRect(b, r.s(16), color.NRGBA{16, 18, 26, 150})
	zones := []homeZone{{b, "calendar"}}
	w := s.week
	switch {
	case !w.calendar:
		text(20, false, "カレンダーが未登録です", 56, weekTop, ink)
		text(16, false, "セットアップページで追加できます", 56, weekTop+weekLine, muted)
		return zones
	case len(w.days) == 0 && !w.loaded:
		text(20, false, "予定を読み込み中", 56, weekTop, ink)
		return zones
	case len(w.days) == 0:
		text(20, false, "1週間の予定はありません", 56, weekTop, ink)
		return zones
	}

	// Each day's heading and then its events, until the tile is full; what does not fit is counted.
	total := 0
	for _, d := range w.days {
		total += len(d.events)
	}
	y, shown := weekTop, 0
	whenFace, nameFace := r.styleFace(true, 17), r.styleFace(false, 19)
	for _, d := range w.days {
		// A heading needs room for at least one event under it, and the last line for "ほか".
		if y+weekLine > weekBottom {
			break
		}
		text(17, true, weekDayHead(d.day, s.now), 56, y, charaInk.accent)
		y += weekLine
		for _, e := range d.events {
			if y > weekBottom || (y+weekLine > weekBottom && shown+1 < total) {
				break
			}
			when := weekWhen(e, s.now)
			r.shadowText(whenFace, when, r.s(68), r.s(y), muted)
			x := 68 + 72
			r.shadowText(nameFace, r.fit(nameFace, e.Summary, r.s(450-x)), r.s(x), r.s(y), ink)
			y += weekLine
			shown++
		}
	}
	if shown < total {
		text(16, false, fmt.Sprintf("ほか %d 件", total-shown), 68, min(y, weekBottom), muted)
	}
	return zones
}

// drawPageDots marks which of the pages is up, under the left column.
func (r *renderer) drawPageDots(page string) {
	n := len(charaPages)
	cx, y, gap, rad := 251, 472, 18, 4
	x0 := cx - gap*(n-1)/2
	for i, p := range charaPages {
		c := color.RGBA{255, 255, 255, 110}
		if p == page {
			c = color.RGBA{255, 255, 255, 235}
		}
		x := x0 + i*gap
		b := image.Rect(r.s(x-rad), r.s(y-rad), r.s(x+rad), r.s(y+rad))
		r.roundFill(b, float64(r.s(rad)), c, c)
	}
}
