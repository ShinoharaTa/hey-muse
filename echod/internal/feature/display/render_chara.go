//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"time"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
	"github.com/HuskerMinion/techo5/echod/internal/lib/locale"
)

// The resident character's pages (chara.go, anim_chara.go). The idle page is the room: the character
// standing at the right, the clock, the weather in two glass tiles, a row of buttons and a status
// pill at the left, and now and then a line in a speech bubble. A turn is a chat with the character:
// what was heard in a bubble on the right, the answer in one on the left, and a card saying the
// character is at work while the answer is on its way. Both are laid out in the Show 5's pixels,
// scaled by r.s.
//
// The idle page's furniture (room, clock, tiles, buttons, pill) changes once a minute at most, so it
// is drawn into a picture kept between frames, and a frame of the character moving costs a copy of
// that, the character and the bubble.

// charaInk is the idle page's palette: light words over the room, which is dark or washed.
var charaInk = struct{ text, muted, glass, rim, accent, ready, bubble, bubbleText, spark color.RGBA }{
	color.RGBA{248, 248, 244, 255}, color.RGBA{205, 212, 218, 255},
	color.RGBA{16, 22, 30, 255}, color.RGBA{255, 255, 255, 255},
	color.RGBA{139, 217, 192, 255}, color.RGBA{86, 214, 128, 255},
	color.RGBA{255, 255, 255, 255}, color.RGBA{40, 46, 54, 255},
	color.RGBA{255, 170, 196, 255},
}

// charaChat is the turn page's palette: a pale room, the way a chat app looks.
var charaChat = struct{ top, bottom, pill, text, muted, mine, mineText, theirs, accent, line color.RGBA }{
	color.RGBA{222, 234, 241, 255}, color.RGBA{243, 247, 250, 255},
	color.RGBA{206, 222, 231, 255}, color.RGBA{38, 48, 56, 255}, color.RGBA{110, 126, 138, 255},
	color.RGBA{34, 128, 126, 255}, color.RGBA{250, 253, 252, 255},
	color.RGBA{255, 255, 255, 255}, color.RGBA{34, 128, 126, 255}, color.RGBA{190, 206, 216, 255},
}

// charaLineEvery is how long each speech-bubble line stays before the next.
const charaLineEvery = 3 * time.Minute

// breathFrame is how often a breathing frame is drawn by day.
const breathFrame = 166 * time.Millisecond

// charaLine is the bubble's line now, or empty with none configured.
func (c *charaSet) charaLine(now time.Time) string {
	if len(c.Lines) == 0 {
		return ""
	}
	return c.Lines[int(now.Unix()/int64(charaLineEvery/time.Second))%len(c.Lines)]
}

// pettedLine is the line for a pat on the head, the ordinary one with none configured.
func (c *charaSet) pettedLine(at time.Time) string {
	if len(c.Petted) == 0 {
		return c.charaLine(at)
	}
	return c.Petted[int(at.UnixMilli()/97)%len(c.Petted)]
}

// charaOn is whether the idle page is the character's: a set is installed and the device is idle,
// with no page of its own (the sunrise, the screensaver, the music) in the way. The drawer, the
// music strip, the volume bar and the cards come over it, as they do over the clock.
func charaOn(s scene) bool {
	return s.chara != nil && s.phase == "idle" && s.sunrise == 0 && s.slideshowScreensaver == nil && !s.nowPlaying
}

// charaTurn is whether a turn is drawn as the chat: a set is installed and a turn is under way.
func charaTurn(s scene) bool {
	if s.chara == nil {
		return false
	}
	switch s.phase {
	case "listening", "thinking", "replying", "lingering":
		return true
	}
	return false
}

// wantFrame asks for the next frame no later than d from now; the soonest ask wins.
func (r *renderer) wantFrame(d time.Duration) {
	if d <= 0 {
		return
	}
	if r.charaNext == 0 || d < r.charaNext {
		r.charaNext = d
	}
}

// shadowText draws words with a soft dark edge under them, so they read over any room.
func (r *renderer) shadowText(f font.Face, v string, x, y int, c color.RGBA) {
	r.text(f, v, x+r.s(2), y+r.s(2), color.RGBA{0, 0, 0, 110})
	r.text(f, v, x, y, c)
}

// glassTile is one see-through tile: dark glass with a light rim.
func (r *renderer) glassTile(b image.Rectangle, rad int) {
	r.glassFill(b, float64(r.s(rad)), charaInk.glass, 0.42, 0.56)
	r.glassRim(b, float64(r.s(rad)), float64(r.s(3))/2, charaInk.rim, 0.42)
}

// charaDay finds the forecast for a calendar day, when there is one.
func charaDay(days forecastDays, day time.Time) (hass.Day, bool) {
	want := day.Local().Format("2006-01-02")
	for _, d := range days {
		if d.When.Local().Format("2006-01-02") == want {
			return d, true
		}
	}
	return hass.Day{}, false
}

// charaPlace is the weather's place as the tiles name it: the place set for the device, up to its first
// comma ("Saitama, Japan" is Saitama), or chara.json's place while none is set.
func charaPlace(c *charaSet, set string) string {
	if name, _, _ := strings.Cut(set, ","); strings.TrimSpace(name) != "" {
		return strings.TrimSpace(name)
	}
	return c.Place
}

// charaFloorAt is where the standing picture's left edge and floor are on this screen, in a layout.
func (r *renderer) charaFloorAt(sc *charaScaled, layout string) (x, floor int) {
	w := sc.idle[0].Bounds().Dx()
	switch layout {
	case layoutChara:
		return r.s(640) - w/2, r.h
	case layoutClock:
		return r.w - w - r.s(36), r.h - r.s(6)
	}
	return r.w - w - r.s(24), r.h
}

// charaSized is the character at the size a layout draws it: large in the character's layout, small
// in the clock's. Each size is scaled once and kept (charaSet.scaled).
// Until that size is ready the standard one stands in.
func (c *charaSet) charaSized(w, h int, layout string) (sc *charaScaled, ready bool) {
	switch layout {
	case layoutChara:
		sc = c.scaledSoon(w, h*94/86)
	case layoutClock:
		sc = c.scaledSoon(w, h*52/86)
	default:
		return c.scaled(w, h), true
	}
	if sc == nil {
		return c.scaled(w, h), false
	}
	return sc, true
}

// charaWarm starts scaling the character for every layout, so the first swipe to one is not kept
// waiting.
func (c *charaSet) charaWarm(w, h int) {
	for _, l := range layouts {
		c.charaSized(w, h, l)
	}
}

// charaFurnitureKey is what the idle page's furniture depends on.
func charaFurnitureKey(s scene) string {
	timer := ""
	if len(s.timers) > 0 {
		timer = s.timers[0].Left.Round(time.Second).String()
	}
	v := charaViewGet()
	week := 0
	for _, d := range s.week.days {
		week = week*31 + len(d.events)
	}
	return fmt.Sprintf("%s|%s|%v|%s|%s|%s|%d|%v|%s|%s|%s|%v%v%d", s.now.Format("2006-01-02 15:04"), s.weatherPlace, s.muted, timer,
		s.weather.Condition, s.weather.Temp, len(s.forecast), s.forecastAt.IsZero(), v.weatherView(), v.layout(),
		charaPage(s.now), s.week.calendar, s.week.loaded, week) + climateKey(s)
}

// drawCharaHome is the idle page.
func (r *renderer) drawCharaHome(s scene) {
	c := s.chara
	layout := charaViewGet().layout()
	if charaPage(s.now) != pageHome {
		// The other pages keep to the left column, as the clock layout does, with the character in
		// its room at the right.
		layout = layoutClock
	}
	sc, ready := c.charaSized(r.w, r.h, layout)
	if !ready {
		r.wantFrame(250 * time.Millisecond)
	}
	if r.charaWarmed != c {
		r.charaWarmed = c
		c.charaWarm(r.w, r.h)
	}
	now := s.now
	night := nightNow(now)

	key := charaFurnitureKey(s) + "|" + c.roomShown()
	if r.charaStatic == nil || r.charaStatic.Bounds() != r.dst.Bounds() || r.charaStaticKey != key {
		r.charaFurniture(s, c.scaled(r.w, r.h), layout)
		r.charaStaticKey = key
	}
	draw.Draw(r.dst, r.dst.Rect, r.charaStatic, image.Point{}, draw.Src)

	// The character: standing at the front, or doing something in the room, or between the two.
	a := &r.chara
	a.phase = "idle"
	x, floor := r.charaFloorAt(sc, layout)
	body := sc.idle[0].Bounds().Add(image.Pt(x, floor-sc.idle[0].Bounds().Dy()))
	poseName, ps := r.poseNow(c, now, layout)
	was, fade := a.pose(now, poseName)
	switch {
	case fade < 1:
		// From one figure to the next: both as they rest, one fading out as the other comes in.
		r.drawFigure(c, sc, was, x, floor, 1-fade)
		r.drawFigure(c, sc, poseName, x, floor, fade)
		r.wantFrame(40 * time.Millisecond)
	case ps != nil:
		r.drawPose(c, poseName, ps, now, night)
		body = ps.rect()
	default:
		r.drawStanding(sc, now, night, x, floor)
	}

	// The speech bubble, over the character's head, rising into place when its line changes.
	line := c.charaLine(now)
	if poseName != "" {
		line = c.poseLine(poseName, now)
	}
	if said := a.saying(now); said != "" {
		line = said
		r.wantFrame(time.Until(a.saidUntil) + 10*time.Millisecond)
	} else if _, _, petting := a.petted(now); petting || (!a.petAt.IsZero() && now.Sub(a.petAt) < 4*time.Second) {
		line = c.pettedLine(a.petAt)
	}
	if line != "" {
		rise, moving := a.bubble(now, line)
		if moving {
			r.wantFrame(80 * time.Millisecond)
		}
		f := r.styleFace(false, 22)
		w := min(r.width(f, line)+r.s(44), r.s(400))
		line = r.fit(f, line, w-r.s(44))
		x1, top0 := r.w-r.s(30), r.s(26)
		if layout == layoutChara {
			// Beside the large character's head, under the weather, rather than over its hair.
			x1, top0 = r.s(30)+w, r.s(236)
		}
		top := top0 + int(float64(r.s(6))*(1-rise))
		bb := image.Rect(x1-w, top, x1, top+r.s(50))
		r.roundFill(bb, float64(r.s(25)), charaInk.bubble, charaInk.bubble)
		r.text(f, line, bb.Min.X+r.s(22), top+r.s(34), charaInk.bubbleText)
	}

	// Taps: the character itself, the weather, and the buttons.
	zones := append([]homeZone{{body, "pet"}}, r.charaZones...)
	r.zmu.Lock()
	r.homeZones = zones
	r.zmu.Unlock()
}

// drawStanding is the character standing at the front: its breathing frame by day, its hop, its eyes,
// the sparkles of a pat.
func (r *renderer) drawStanding(sc *charaScaled, now time.Time, night bool, x, floor int) {
	a := &r.chara
	dy, shape, bounceNext := a.bounce(now)
	r.wantFrame(bounceNext)
	eyes, blinkNext := a.blink(now, night, sc.idleExpr[exprEyesHalf].img != nil)
	r.wantFrame(blinkNext)
	if blinkNext == 0 {
		if until := a.untilBlink(now); until > 0 && until < 2*time.Second {
			r.wantFrame(until)
		}
	}
	smile, sparkle, petting := a.petted(now)
	frame := 0
	if !night && eyes == "" && shape == "" && !petting {
		frame = breath(now)
		r.wantFrame(breathFrame)
	}
	pic := sc.idle[frame]
	switch shape {
	case "squash":
		pic = sc.squash
	case "stretch":
		pic = sc.stretch
	}
	px := x + (sc.idle[0].Bounds().Dx()-pic.Bounds().Dx())/2
	at := image.Pt(px, floor-pic.Bounds().Dy()+dy)
	draw.Draw(r.dst, pic.Bounds().Add(at), pic, image.Point{}, draw.Over)
	if shape == "" {
		// The face sits where it does on the resting picture, lifted by what the breath added under it.
		expr := eyes
		if smile && sc.idleExpr[exprHappy].img != nil {
			expr = exprHappy
		}
		if p, ok := sc.idleExpr[expr]; ok && expr != "" {
			h0 := sc.idle[0].Bounds().Dy()
			grown := float64(pic.Bounds().Dy()-h0) / float64(h0)
			lift := int(float64(h0-p.at.Y)*grown + 0.5)
			drawPatch(r.dst, sc.idleExpr, expr, image.Pt(px, floor-h0+dy), -lift)
		}
	}
	if petting && sparkle < 1 {
		// Three sparks rising from the head and fading.
		head := image.Pt(x+sc.idle[0].Bounds().Dx()/2, floor-sc.idle[0].Bounds().Dy()+r.s(30))
		for i, off := range []image.Point{{-50, 0}, {0, -16}, {46, 4}} {
			p := head.Add(image.Pt(r.s(off.X), r.s(off.Y)-int(float64(r.s(20))*sparkle)))
			rad := r.s(7 - i)
			r.glassFill(image.Rect(p.X-rad, p.Y-rad, p.X+rad, p.Y+rad), float64(rad), charaInk.spark, 1-sparkle, 1-sparkle)
		}
		r.wantFrame(80 * time.Millisecond)
	}
}

// drawPose is the character doing something in the room, blinking.
func (r *renderer) drawPose(c *charaSet, name string, ps *charaPoseScaled, now time.Time, night bool) {
	draw.Draw(r.dst, ps.rect(), c.litIn(name, ps.img), image.Point{}, draw.Over)
	eyes, next := r.chara.blink(now, night, false)
	r.wantFrame(next)
	if next == 0 {
		if until := r.chara.untilBlink(now); until > 0 && until < 2*time.Second {
			r.wantFrame(until)
		}
	}
	if eyes != "" && ps.eyes.img != nil {
		b := ps.eyes.img.Bounds()
		draw.Draw(r.dst, b.Add(ps.at.Add(ps.eyes.at)), c.litIn(name+" eyes", ps.eyes.img), b.Min, draw.Over)
	}
}

// drawFigure is a figure at rest through an alpha, for a cross-fade: standing ("") or a pose.
func (r *renderer) drawFigure(c *charaSet, sc *charaScaled, name string, x, floor int, alpha float64) {
	if name == "" {
		drawAlpha(r.dst, sc.idle[0], image.Pt(x, floor-sc.idle[0].Bounds().Dy()), alpha)
		return
	}
	if ps := c.poseScaled(name, r.w, r.h); ps != nil {
		drawAlpha(r.dst, c.litIn(name, ps.img), ps.at, alpha)
	}
}

// charaFurniture draws everything on the idle page but the character and the bubble into the
// picture kept between frames, and remembers where its buttons are.
func (r *renderer) charaFurniture(s scene, sc *charaScaled, layout string) {
	c := s.chara
	if r.charaStatic == nil || r.charaStatic.Bounds() != r.dst.Bounds() {
		r.charaStatic = image.NewRGBA(r.dst.Bounds())
	}
	// Draw into the kept picture by swapping it in as the canvas for the duration.
	dst := r.dst
	r.dst = r.charaStatic
	defer func() { r.dst = dst }()

	if room := c.roomAt(r.w, r.h, s.now, weatherNow(s.weather, s.forecast, s.now)); room != nil {
		draw.Draw(r.dst, r.dst.Rect, room, image.Point{}, draw.Src)
	} else if sc.bg != nil {
		draw.Draw(r.dst, r.dst.Rect, sc.bg, image.Point{}, draw.Src)
	} else {
		r.glassBackdrop()
	}
	rect := func(x, y, w, h int) image.Rectangle { return image.Rect(r.s(x), r.s(y), r.s(x+w), r.s(y+h)) }
	text := func(size int, bold bool, v string, x, y int, c color.RGBA) {
		r.shadowText(r.styleFace(bold, size), v, r.s(x), r.s(y), c)
	}
	ink, muted := charaInk.text, charaInk.muted

	page := charaPage(s.now)
	if len(charaPages) > 1 {
		defer r.drawPageDots(page)
	}
	switch page {
	case pageWeek:
		r.charaZones = r.drawCharaWeek(s, rect, text)
		r.charaPill(s, 36, 412, 430)
		return
	case pageTemp:
		r.charaZones = r.drawCharaTemp(s, rect, text)
		r.charaPill(s, 36, 412, 430)
		return
	}
	date := fmt.Sprintf("%d年%d月%d日（%s）", s.now.Year(), s.now.Month(), s.now.Day(), []string{"日", "月", "火", "水", "木", "金", "土"}[s.now.Weekday()])
	if layout != layoutStandard {
		r.charaFurnitureAlt(s, layout, date, rect, text)
		return
	}

	// The clock and the date.
	text(108, true, s.now.Format("15:04"), 30, 150, ink)
	text(24, false, date, 36, 190, muted)

	// Two weather tiles: today and tomorrow. With no forecast yet, one tile says what is known.
	place := charaPlace(c, s.weatherPlace)
	label := func(day string) string {
		if place == "" {
			return day
		}
		return day + "・" + place
	}
	tile := func(x int, head string, d hass.Day, ok bool) {
		b := rect(x, 214, 274, 104)
		r.glassTile(b, 16)
		text(19, false, head, x+18, 240, muted)
		if !ok {
			line := "天気を取得中"
			if s.weather.Condition != "" {
				line = locale.Sky(s.weather.Condition, "ja") + "  " + s.weather.Temp
			} else if !s.forecastAt.IsZero() {
				line = "天気を更新できません"
			}
			text(22, false, line, x+18, 282, ink)
			return
		}
		r.weatherIcon(d.Condition, r.s(x+240), r.s(238), r.s(40))
		f := r.styleFace(true, 28)
		r.shadowText(f, r.fit(f, locale.Sky(d.Condition, "ja"), r.s(200)), r.s(x+18), r.s(275), ink)
		line := fmt.Sprintf("%.0f° / %.0f°", d.High, d.Low)
		if d.Rain >= 0 {
			line += fmt.Sprintf("  雨%d%%", d.Rain)
		}
		text(20, false, line, x+18, 306, ink)
	}
	today, okToday := charaDay(s.forecast, s.now)
	switch view := charaViewGet().weatherView(); {
	case view == tileWeek && okToday:
		r.charaWeekTile(s, rect(36, 214, 564, 104), label("週間"))
	case view == tileNow && (okToday || s.weather.Temp != ""):
		r.charaNowTile(s, rect(36, 214, 564, 104), label("いま"), today, okToday)
	default:
		tomorrow, okTomorrow := charaDay(s.forecast, s.now.AddDate(0, 0, 1))
		tile(36, label("今日"), today, okToday)
		tile(326, label("明日"), tomorrow, okTomorrow)
	}
	// A tap on the tiles steps to the next view; the 天気 button opens the forecast page.
	zones := []homeZone{{rect(36, 214, 564, 104), "weathertile"}}

	// The buttons.
	buttons := []struct{ label, action, icon string }{
		{"話す", "talk", "mdi:microphone"}, {"ラジオ", "radio", "mdi:radio"},
		{"天気", "weather", "mdi:weather-partly-cloudy"}, {"設定", "settings", "mdi:cog-outline"},
	}
	for i, bt := range buttons {
		x := 36 + i*145
		b := rect(x, 336, 131, 54)
		r.glassTile(b, 14)
		r.mdiIcon(bt.icon, r.s(x+14), r.s(349), 28, charaInk.accent)
		text(22, true, bt.label, x+50, 371, ink)
		zones = append(zones, homeZone{b, bt.action})
	}

	// The status pill: what the device is doing, and what to say to it.
	r.charaPill(s, 36, 408, 564)
	r.charaZones = zones
}

// charaPill is the status pill at x, y, w wide in the Show 5's pixels: whether the device is ready
// or its microphone is off, and the first timer's time left.
func (r *renderer) charaPill(s scene, x, y, w int) {
	rect := func(x, y, w, h int) image.Rectangle { return image.Rect(r.s(x), r.s(y), r.s(x+w), r.s(y+h)) }
	r.glassTile(rect(x, y, w, 46), 23)
	dot, status := charaInk.ready, "Ready · Hey Muse"
	if s.muted {
		dot, status = color.RGBA{232, 98, 98, 255}, "マイクオフ"
	}
	r.roundFill(rect(x+18, y+16, 14, 14), float64(r.s(7)), dot, dot)
	r.shadowText(r.styleFace(false, 20), status, r.s(x+44), r.s(y+31), charaInk.text)
	if len(s.timers) > 0 {
		left := s.timers[0].Left.Round(time.Second)
		r.rightText(r.styleFace(false, 20), fmt.Sprintf("タイマー %d:%02d", int(left.Minutes()), int(left.Seconds())%60), r.s(x+w-18), r.s(y+31), charaInk.accent)
	}
}

// charaFurnitureAlt is the furniture of the layouts other than the standard one: no buttons, the
// clock and the weather where the layout puts them. A tap on the weather opens the forecast page;
// anywhere else not on the character starts a turn, as on the plain clock.
func (r *renderer) charaFurnitureAlt(s scene, layout, date string, rect func(x, y, w, h int) image.Rectangle,
	text func(size int, bold bool, v string, x, y int, c color.RGBA)) {
	ink, muted := charaInk.text, charaInk.muted
	today, okToday := charaDay(s.forecast, s.now)
	sky := ""
	if okToday {
		sky = fmt.Sprintf("%s  %.0f° / %.0f°", locale.Sky(today.Condition, "ja"), today.High, today.Low)
		if today.Rain >= 0 {
			sky += fmt.Sprintf("  雨%d%%", today.Rain)
		}
	} else if s.weather.Condition != "" {
		sky = locale.Sky(s.weather.Condition, "ja") + "  " + s.weather.Temp
	}
	var zones []homeZone
	switch layout {
	case layoutChara:
		text(64, true, s.now.Format("15:04"), 30, 92, ink)
		text(20, false, date, 34, 124, muted)
		if sky != "" {
			b := rect(30, 142, 300, 70)
			r.glassTile(b, 16)
			if okToday {
				r.weatherIcon(today.Condition, r.s(64), r.s(177), r.s(40))
			}
			text(18, false, "今日", 102, 170, muted)
			f := r.styleFace(false, 19)
			r.shadowText(f, r.fit(f, sky, r.s(216)), r.s(102), r.s(198), ink)
			zones = append(zones, homeZone{b, "weather"})
		}
		r.charaPill(s, 30, 418, 300)
	case layoutClock:
		zones = r.drawClockAgenda(s, date, rect, text)
	}
	r.charaZones = zones
}

// drawCharaTurn is the chat page a turn is shown as.
func (r *renderer) drawCharaTurn(s scene) {
	c := s.chara
	sc := c.scaled(r.w, r.h)
	p := charaChat
	now := s.now
	a := &r.chara
	a.turnPhase(now, s.phase)
	dy, _, bounceNext := a.bounce(now)
	r.wantFrame(bounceNext)
	// The room: pale, a little darker at the top.
	for y := 0; y < r.h; y++ {
		col := lerp(p.top, p.bottom, float64(y)/float64(max(r.h-1, 1)))
		draw.Draw(r.dst, image.Rect(0, y, r.w, y+1), image.NewUniform(col), image.Point{}, draw.Src)
	}
	rect := func(x, y, w, h int) image.Rectangle { return image.Rect(r.s(x), r.s(y), r.s(x+w), r.s(y+h)) }
	text := func(size int, bold bool, v string, x, y int, c color.RGBA) {
		r.text(r.styleFace(bold, size), v, r.s(x), r.s(y), c)
	}

	// The header: the way back, who this is and what they are doing, the time.
	r.roundFill(rect(24, 16, 150, 44), float64(r.s(22)), p.pill, p.pill)
	text(22, false, "‹ 待機画面", 44, 46, p.text)
	ib := sc.icon.Bounds()
	draw.Draw(r.dst, ib.Add(image.Pt(r.s(196), r.s(38)-ib.Dy()/2+dy)), sc.icon, ib.Min, draw.Over)
	state := "オンライン"
	switch s.phase {
	case "listening":
		state = "聞いています"
	case "thinking":
		state = "作業中"
	case "replying":
		if s.voiceAudio {
			state = "話しています"
		}
	}
	nameX := 196 + ib.Dx()*960/max(r.w, 1) + 14
	text(26, true, c.Name, nameX, 42, p.text)
	text(18, false, state, nameX, 66, p.muted)
	r.rightText(r.styleFace(false, 24), now.Format("15:04"), r.s(930), r.s(46), p.muted)

	y := 96
	// What was heard, on the right, in the owner's color.
	if s.heard != "" || s.phase == "listening" {
		f := r.styleFace(false, 24)
		lines := []string{"…"}
		if s.heard != "" {
			lines = r.wrap(f, s.heard, r.s(560))
			if len(lines) > 3 {
				lines = append(lines[:2], r.fit(f, lines[2]+" "+lines[len(lines)-1], r.s(560)))
			}
		}
		w := 0
		for _, l := range lines {
			w = max(w, r.width(f, l))
		}
		w += r.s(40)
		h := r.s(26 + 34*len(lines))
		b := image.Rect(r.s(936)-w, r.s(y), r.s(936), r.s(y)+h)
		r.roundFill(b, float64(r.s(20)), p.mine, p.mine)
		for i, l := range lines {
			r.text(f, l, b.Min.X+r.s(20), r.s(y+42+34*i), p.mineText)
		}
		if s.heard == "" {
			// Listening: three dots in place of words, on the 400 ms clock every dot here keeps.
			for i := 0; i < 3; i++ {
				col := color.RGBA{255, 255, 255, 120}
				if int(now.UnixMilli()/400%3) == i {
					col = p.mineText
				}
				r.roundFill(image.Rect(b.Min.X+r.s(20+i*18), r.s(y+30), b.Min.X+r.s(30+i*18), r.s(y+40)), float64(r.s(5)), col, col)
			}
			r.wantFrame(400*time.Millisecond - time.Duration(now.UnixMilli()%400)*time.Millisecond)
		}
		y += 26 + 34*len(lines) + 16
	}

	footer := "タップで会話を中断"
	switch {
	case s.reply != "":
		// The answer, on the left, with the character's face beside it. A long one turns pages.
		f := r.styleFace(false, 26)
		v := &r.turnPanel
		width := r.s(620)
		if v.text != s.reply || v.size != 26 || v.width != width {
			v.lines = r.wrap(f, s.reply, width)
			v.text, v.size, v.width = s.reply, 26, width
		}
		rows := max(1, (440-y-80)/38)
		pages := max(1, (len(v.lines)+rows-1)/rows)
		r.zmu.Lock()
		page := min(max(0, v.page), pages-1)
		v.page = page
		prev, next := rect(700, 420, 100, 40), rect(812, 420, 100, 40)
		if page > 0 {
			v.prev = prev
		}
		if page+1 < pages {
			v.next = next
		}
		r.zmu.Unlock()
		shown := v.lines[page*rows : min((page+1)*rows, len(v.lines))]
		w := 0
		for _, l := range shown {
			w = max(w, r.width(f, l))
		}
		w += r.s(44)
		h := r.s(26 + 38*len(shown))
		x0 := r.s(24) + ib.Dx() + r.s(12)
		b := image.Rect(x0, r.s(y), x0+w, r.s(y)+h)
		r.roundFill(b, float64(r.s(20)), p.theirs, p.theirs)
		draw.Draw(r.dst, ib.Add(image.Pt(r.s(24), b.Max.Y-ib.Dy())), sc.icon, ib.Min, draw.Over)
		for i, l := range shown {
			r.text(f, l, b.Min.X+r.s(22), r.s(y+44+38*i), p.text)
		}
		if pages > 1 {
			text(18, false, fmt.Sprintf("%d / %d", page+1, pages), 640, 447, p.muted)
			if page > 0 {
				r.roundFill(prev, float64(r.s(12)), p.pill, p.pill)
				text(20, true, "前へ", 728, 448, p.accent)
			}
			if page+1 < pages {
				r.roundFill(next, float64(r.s(12)), p.pill, p.pill)
				text(20, true, "次へ", 840, 448, p.accent)
			}
		}
		if s.phase == "lingering" {
			footer = "タップして話す"
		}
	case s.phase == "thinking" || s.phase == "replying":
		// At work: the busy picture, writing and now and then looking up, blinking; a thought
		// bubble of three dots over its head; and two lines, the second with the same dots.
		b := rect(24, max(y, 270), 600, 120)
		r.roundFill(b, float64(r.s(20)), p.theirs, p.theirs)
		bb := sc.busy.Bounds()
		at := image.Pt(b.Min.X+r.s(18), b.Max.Y-bb.Dy()-r.s(8)+dy)
		draw.Draw(r.dst, bb.Add(at), sc.busy, bb.Min, draw.Over)
		eyes, blinkNext := a.blink(now, false, false)
		r.wantFrame(blinkNext)
		if eyes != "" {
			drawPatch(r.dst, sc.busyExpr, exprEyesClosed, at, 0)
		} else if a.thinkingFace(now) {
			drawPatch(r.dst, sc.busyExpr, exprLookup, at, 0)
		}
		lit := int(now.UnixMilli() / 400 % 4)
		for i := 0; i < 3; i++ {
			col := p.line
			if i < lit {
				col = p.accent
			}
			cx, cy := at.X+bb.Dx()+r.s(2+i*8), at.Y-r.s(2+i*5)
			rad := r.s(3 + i)
			r.roundFill(image.Rect(cx-rad, cy-rad, cx+rad, cy+rad), float64(rad), col, col)
		}
		tx := at.X + bb.Dx() + r.s(32)
		r.text(r.styleFace(true, 26), c.Name+" が作業中", tx, b.Min.Y+r.s(52), p.text)
		dots := []string{"", "·", "··", "···"}[lit]
		r.text(r.styleFace(false, 20), "回答を準備しています"+dots, tx, b.Min.Y+r.s(86), p.muted)
		r.wantFrame(400*time.Millisecond - time.Duration(now.UnixMilli()%400)*time.Millisecond)
	}

	// The foot: what a tap does.
	fb := rect(24, 436, 912, 36)
	r.roundFill(fb, float64(r.s(12)), p.pill, p.pill)
	text(20, false, footer, 44, 461, p.accent)
}

// drawCharaSplash puts the character on the boot splash, above the name, and says who it is.
func (r *renderer) drawCharaSplash(c *charaSet, s *splash) {
	sc := c.scaled(r.w, r.h)
	pic := fitHeight(sc.idle[0], r.h*50/100)
	b := pic.Bounds()
	// The name is the splash's own, under the picture, with room left under it for the two lines
	// splashWaiting may add; the Muse sprite, if one is installed, gives way to the character.
	s.set, s.face = nil, r.big
	m := s.face.Metrics()
	rise, drop := m.CapHeight.Round(), m.Descent.Round()
	s.nameX = (r.w - r.width(s.face, markHey+markMuse)) / 2
	total := b.Dy() + r.s(markGapBase) + rise
	top := max(r.s(12), (r.h-total)/2-r.s(34))
	draw.Draw(r.dst, b.Add(image.Pt((r.w-b.Dx())/2, top)), pic, b.Min, draw.Over)
	s.baseline = top + total
	s.below = s.baseline + drop
	s.cx, s.cy = float64(r.w)/2, float64(top)+float64(b.Dy())/2
	s.from = float64(b.Dx())/2 + float64(r.s(arcClearBase))
}

// charaWeekTile is five days in one wide tile: the day, the sky, the range and the chance of rain.
func (r *renderer) charaWeekTile(s scene, b image.Rectangle, head string) {
	r.glassTile(b, 16)
	ink, muted := charaInk.text, charaInk.muted
	r.shadowText(r.styleFace(false, 17), head, b.Min.X+r.s(18), b.Min.Y+r.s(22), muted)
	names := []string{"日", "月", "火", "水", "木", "金", "土"}
	const n = 5
	colW := (b.Dx() - r.s(24)) / n
	center := func(f font.Face, v string, cx, y int, c color.RGBA) {
		r.shadowText(f, v, cx-r.width(f, v)/2, y, c)
	}
	for i := range n {
		day := s.now.AddDate(0, 0, i)
		d, ok := charaDay(s.forecast, day)
		cx := b.Min.X + r.s(12) + colW*i + colW/2
		name := names[day.Weekday()]
		switch i {
		case 0:
			name = "今日"
		case 1:
			name = "明日"
		}
		center(r.styleFace(true, 17), name, cx, b.Min.Y+r.s(44), ink)
		if !ok {
			center(r.styleFace(false, 17), "—", cx, b.Min.Y+r.s(78), muted)
			continue
		}
		r.weatherIcon(d.Condition, cx, b.Min.Y+r.s(60), r.s(26))
		center(r.styleFace(false, 17), fmt.Sprintf("%.0f°/%.0f°", d.High, d.Low), cx, b.Min.Y+r.s(86), ink)
		if d.Rain >= 0 {
			center(r.styleFace(false, 14), fmt.Sprintf("%d%%", d.Rain), cx, b.Min.Y+r.s(101), charaInk.accent)
		}
	}
}

// charaNowTile is the temperature now, large, beside the sky and today's range.
func (r *renderer) charaNowTile(s scene, b image.Rectangle, head string, today hass.Day, okToday bool) {
	r.glassTile(b, 16)
	ink, muted := charaInk.text, charaInk.muted
	r.shadowText(r.styleFace(false, 17), head, b.Min.X+r.s(18), b.Min.Y+r.s(22), muted)
	cond := s.weather.Condition
	if cond == "" && okToday {
		cond = today.Condition
	}
	temp := s.weather.Temp
	if temp == "" {
		temp = "--°"
	}
	big := r.styleFace(true, 58)
	r.shadowText(big, temp, b.Min.X+r.s(18), b.Min.Y+r.s(88), ink)
	x := b.Min.X + r.s(30) + r.width(big, temp)
	if cond != "" {
		r.weatherIcon(cond, x+r.s(30), b.Min.Y+r.s(58), r.s(44))
		x += r.s(70)
		r.shadowText(r.styleFace(true, 26), locale.Sky(cond, "ja"), x, b.Min.Y+r.s(56), ink)
	}
	if okToday {
		line := fmt.Sprintf("今日 %.0f° / %.0f°", today.High, today.Low)
		if today.Rain >= 0 {
			line += fmt.Sprintf("  雨%d%%", today.Rain)
		}
		r.shadowText(r.styleFace(false, 20), line, x, b.Min.Y+r.s(88), ink)
	}
}
