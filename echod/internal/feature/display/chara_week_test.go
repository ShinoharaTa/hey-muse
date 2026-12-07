//go:build !dot && !spot

package display

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// pinCharaPage puts page p up for one test.
func pinCharaPage(t *testing.T, p string, at time.Time) {
	charaPageMu.Lock()
	cur, was := charaPageCur, charaPageAt
	charaPageCur, charaPageAt = p, at
	charaPageMu.Unlock()
	t.Cleanup(func() {
		charaPageMu.Lock()
		charaPageCur, charaPageAt = cur, was
		charaPageMu.Unlock()
	})
}

// A swipe moves a page at a time and stops at the ends, and a page left alone goes back home.
func TestStepPageStopsAtTheEndsAndTimesOut(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	pinCharaPage(t, pageHome, now)
	if p, moved := stepPage(-1, now); moved || p != pageHome {
		t.Fatalf("a swipe back from home went to %q", p)
	}
	last := charaPages[len(charaPages)-1]
	for range charaPages {
		stepPage(+1, now)
	}
	if p, moved := stepPage(+1, now); moved || p != last {
		t.Fatalf("a swipe past the last page went to %q", p)
	}
	touchPage(now.Add(time.Minute))
	if p := charaPage(now.Add(time.Minute + charaPageFor - time.Second)); p != last {
		t.Errorf("a touched page went home early: %q", p)
	}
	if p := charaPage(now.Add(time.Minute + charaPageFor)); p != pageHome {
		t.Errorf("an untouched page stayed up: %q", p)
	}
}

func TestWeekOfSortsAndSkips(t *testing.T) {
	now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.Local)
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, time.Local) }
	over := hass.Event{Summary: "朝会", Start: at(8, 9, 0), End: at(8, 9, 30)}
	running := hass.Event{Summary: "作業", Start: at(8, 15, 0), End: at(8, 17, 0)}
	trip := hass.Event{Summary: "出張", Start: at(9, 0, 0), End: at(11, 0, 0), AllDay: true}
	dentist := hass.Event{Summary: "歯医者", Start: at(9, 18, 0), End: at(9, 19, 0)}
	all := make([][]hass.Event, weekDays)
	all[0] = []hass.Event{running, over}
	all[1] = []hass.Event{dentist, trip}
	all[2] = []hass.Event{trip}
	days := weekOf(all, now)
	if len(days) != 2 || len(days[0].events) != 1 || days[0].events[0].Summary != "作業" {
		t.Fatalf("days %+v", days)
	}
	if ev := days[1].events; len(ev) != 2 || ev[0].Summary != "出張" || ev[1].Summary != "歯医者" {
		t.Fatalf("tomorrow %+v", ev)
	}
	if got := weekDayHead(days[1].day, now); got != "12/9（水） 明日" {
		t.Errorf("heading %q", got)
	}
	for e, want := range map[*hass.Event]string{&running: "〜17:00", &trip: "終日", &dentist: "18:00"} {
		if got := weekWhen(*e, now); got != want {
			t.Errorf("%s: %q, want %q", e.Summary, got, want)
		}
	}
}

// TestCharaWeekDraws draws the week page full, empty and with no calendar; SHOW_PREVIEW names a
// directory for the PNGs.
func TestCharaWeekDraws(t *testing.T) {
	pinCharaView(t, charaView{})
	now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.Local)
	pinCharaPage(t, pageWeek, now)
	c := testChara()
	day := func(i, h int) time.Time { return time.Date(2026, 12, 8+i, h, 0, 0, 0, time.Local) }
	ev := func(name string, i, h int) hass.Event {
		return hass.Event{Summary: name, Start: day(i, h), End: day(i, h+1)}
	}
	full := charaWeek{calendar: true, loaded: true, days: []charaWeekDay{
		{day(0, 0), []hass.Event{ev("歯医者", 0, 16), ev("買い物", 0, 18)}},
		{day(1, 0), []hass.Event{{Summary: "出張（大阪）", Start: day(1, 0), End: day(3, 0), AllDay: true}, ev("新幹線 のぞみ 21 号", 1, 9)}},
		{day(3, 0), []hass.Event{ev("チームの打ち合わせ（オンライン）", 3, 10)}},
		{day(4, 0), []hass.Event{ev("ジム", 4, 19), ev("夕食の約束", 4, 20)}},
		{day(6, 0), []hass.Event{ev("映画", 6, 13), ev("ゴミ出し", 6, 7)}},
	}}
	sky := home.Weather{Condition: "cloudy", Temp: "12°"}
	scenes := map[string]scene{
		"week":        {now: now, phase: "idle", chara: c, weather: sky, week: full, agenda: charaAgenda{calendar: true, loaded: true}},
		"week-empty":  {now: now, phase: "idle", chara: c, weather: sky, week: charaWeek{calendar: true, loaded: true}},
		"week-no-cal": {now: now, phase: "idle", chara: c, weather: sky},
	}
	dir := os.Getenv("SHOW_PREVIEW")
	for name, s := range scenes {
		img := image.NewRGBA(image.Rect(0, 0, showWide, showHigh))
		r := newRenderer(img)
		r.draw(s)
		var acts []string
		for _, z := range r.homeZones {
			acts = append(acts, z.action)
		}
		if len(acts) != 2 || acts[1] != "calendar" {
			t.Errorf("%s: zones %v, want the character and the calendar", name, acts)
		}
		if dir != "" {
			f, _ := os.Create(filepath.Join(dir, name+".png"))
			png.Encode(f, img)
			f.Close()
		}
	}
}
