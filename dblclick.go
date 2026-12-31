package main

import (
	"image"
	"math"
	"time"

	"github.com/aarzilli/yacco/util"

	"golang.org/x/mobile/event/mouse"
)

const (
	doubleClickMaxDist  = 5
	doubleClickMaxDelay = 200 * time.Millisecond
)

// doubleClickFilter converts mouse button presses into
// util.MouseDownEvents, counting double and triple clicks.
// The zero value is ready to use.
type doubleClickFilter struct {
	dblclickp   image.Point
	dblclickc   int
	dblclickbtn mouse.Button
	dblclickt   time.Time
}

// mouseDown returns the util.MouseDownEvent corresponding to e, which must
// be the press of a mouse button.
func (dcf *doubleClickFilter) mouseDown(e mouse.Event) util.MouseDownEvent {
	where := image.Point{int(e.X), int(e.Y)}
	now := time.Now()
	dist := math.Hypot(float64(dcf.dblclickp.X-where.X), float64(dcf.dblclickp.Y-where.Y))

	if (e.Button == dcf.dblclickbtn) && (dist < doubleClickMaxDist) && (now.Sub(dcf.dblclickt) < doubleClickMaxDelay) {
		dcf.dblclickc++
	} else {
		dcf.dblclickbtn = e.Button
		dcf.dblclickp = where
		dcf.dblclickc = 1
	}
	dcf.dblclickt = now

	if dcf.dblclickc > 3 {
		dcf.dblclickc = 1
	}

	return util.MouseDownEvent{
		Where:     where,
		Which:     e.Button,
		Count:     dcf.dblclickc,
		Modifiers: e.Modifiers,
	}
}
