//go:build !dot && !spot

package display

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// What the person chose for the character's idle page, kept beside the pictures so it survives a
// restart: which weather the tiles show. The file is the daemon's to write; chara.json stays the
// person's.

const charaViewFile = "view.json"

// The weather tiles' views, in the order a tap steps through them.
const (
	tileDays = "days" // today and tomorrow, side by side
	tileWeek = "week" // five days in one wide tile
	tileNow  = "now"  // the temperature now, large, with today's range
)

var tileViews = []string{tileDays, tileWeek, tileNow}

type charaView struct {
	Weather string `json:"weather,omitempty"`
	Layout  string `json:"layout,omitempty"`
}

// The idle page's home layouts, chosen on the settings sheet (Home layout).
const (
	layoutStandard = "standard" // the clock, two tiles and the buttons at the left, the character at the right
	layoutChara    = "chara"    // the character large near the middle, a small clock and the weather at the top left
	layoutClock    = "clock"    // the clock, the next hours' weather and the calendar, the character in the room
)

var layouts = []string{layoutStandard, layoutChara, layoutClock}

// layoutNames are the layouts as the settings sheet lists them.
var layoutNames = map[string]string{layoutStandard: "いつもの", layoutChara: "キャラ大", layoutClock: "時計大"}

// layout is the page's layout, the clock's (with what is coming up) unless something else was chosen.
func (v charaView) layout() string {
	for _, l := range layouts {
		if v.Layout == l {
			return l
		}
	}
	return layoutClock
}

// charaInstalled is whether the device has a character, so the settings sheet offers its layouts.
var charaInstalled atomic.Bool

// charaLayoutRows is the Home layout row of the settings sheet, with a character installed.
func charaLayoutRows() []settingRow {
	if !charaInstalled.Load() {
		return nil
	}
	return []settingRow{{id: "charalayout", label: "Home layout", sub: "The character's home page; swipe for the others",
		kind: ctlChoice, value: layoutNames[charaViewGet().layout()]}}
}

// layoutPicker is the Home layout row's list.
func layoutPicker() pickerView {
	p := pickerView{title: "Home layout", cur: layoutIndex()}
	for _, l := range layouts {
		p.opts = append(p.opts, layoutNames[l])
	}
	return p
}

// setLayout keeps layout l as the home's, from the settings sheet.
func setLayout(l string) {
	charaViewSet(func(v *charaView) { v.Layout = l })
}

// layoutIndex is the place of the home's layout in layouts.
func layoutIndex() int {
	cur := charaViewGet().layout()
	for i, l := range layouts {
		if l == cur {
			return i
		}
	}
	return 0
}

// The idle page's pages, in the order a swipe to the left steps through them: the home in its
// layout, then what is on the calendar this week. A swipe stops at either end.
const (
	pageHome = "home"
	pageTemp = "temp" // the temperature against the past five years (chara_temp.go)
	pageWeek = "week" // the calendar from today for a week (chara_week.go)
)

var charaPages = []string{pageHome, pageTemp, pageWeek}

// pageNames are what a swipe says it turned to.
var pageNames = map[string]string{pageHome: "ホーム", pageTemp: "気温", pageWeek: "予定"}

// charaPageFor is how long a page other than the home stays up untouched.
const charaPageFor = 2 * time.Minute

var (
	charaPageMu  sync.Mutex
	charaPageCur = pageHome
	charaPageAt  time.Time
)

// charaPage is the page up at now: the home, once the one turned to has been left untouched for
// charaPageFor.
func charaPage(now time.Time) string {
	charaPageMu.Lock()
	defer charaPageMu.Unlock()
	if charaPageCur != pageHome && now.Sub(charaPageAt) >= charaPageFor {
		charaPageCur = pageHome
	}
	return charaPageCur
}

// stepPage turns to the next page (+1) or the one before (-1), and returns it and whether it moved:
// at either end it stays.
func stepPage(step int, now time.Time) (string, bool) {
	cur := charaPage(now)
	charaPageMu.Lock()
	defer charaPageMu.Unlock()
	for i, p := range charaPages {
		if p != cur {
			continue
		}
		j := i + step
		if j < 0 || j >= len(charaPages) {
			return cur, false
		}
		charaPageCur, charaPageAt = charaPages[j], now
		return charaPageCur, true
	}
	return cur, false
}

// touchPage keeps the page up for another charaPageFor from now: a tap on it is looking at it.
func touchPage(now time.Time) {
	charaPageMu.Lock()
	charaPageAt = now
	charaPageMu.Unlock()
}

// goHomePage puts the home back up at once.
func goHomePage() {
	charaPageMu.Lock()
	charaPageCur = pageHome
	charaPageMu.Unlock()
}

var (
	charaViewMu   sync.Mutex
	charaViewSeen bool
	charaViewNow  charaView
)

// charaViewGet is the saved choice, read from the file the first time it is asked for.
func charaViewGet() charaView {
	charaViewMu.Lock()
	defer charaViewMu.Unlock()
	if !charaViewSeen {
		charaViewSeen = true
		if b, err := os.ReadFile(filepath.Join(charaDir, charaViewFile)); err == nil {
			if err := json.Unmarshal(b, &charaViewNow); err != nil {
				slog.Warn("character view not read", "err", err)
			}
		}
	}
	return charaViewNow
}

// charaViewSet changes the choice and saves it.
func charaViewSet(change func(*charaView)) {
	v := charaViewGet()
	change(&v)
	charaViewMu.Lock()
	charaViewNow = v
	charaViewMu.Unlock()
	b, _ := json.Marshal(v)
	path := filepath.Join(charaDir, charaViewFile)
	if err := os.WriteFile(path+".tmp", b, 0o644); err == nil {
		err = os.Rename(path+".tmp", path)
		if err != nil {
			slog.Warn("character view not saved", "err", err)
		}
	} else {
		slog.Warn("character view not saved", "err", err)
	}
}

// weatherView is the tiles' view, today and tomorrow unless something else was chosen.
func (v charaView) weatherView() string {
	for _, w := range tileViews {
		if v.Weather == w {
			return w
		}
	}
	return tileDays
}

// nextWeatherView steps the tiles to the next view.
func nextWeatherView() {
	charaViewSet(func(v *charaView) {
		cur := v.weatherView()
		for i, w := range tileViews {
			if w == cur {
				v.Weather = tileViews[(i+1)%len(tileViews)]
				return
			}
		}
	})
}
