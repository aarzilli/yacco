//go:build !gio

package main

import (
	"image"
	"image/draw"
	"sync"
	"time"

	"github.com/aarzilli/yacco/clipboard"
	"github.com/aarzilli/yacco/config"
	"github.com/aarzilli/yacco/ibus"
	"github.com/aarzilli/yacco/util"

	"golang.org/x/exp/shiny/driver"
	"golang.org/x/exp/shiny/screen"

	"golang.org/x/mobile/event/key"
	"golang.org/x/mobile/event/lifecycle"
	"golang.org/x/mobile/event/paint"
)

type backendWindow struct {
	screen screen.Screen
	wnd    screen.Window
	wndb   screen.Buffer

	invalidRects    []image.Rectangle
	uploadMutex     sync.Mutex
	uploaderRunning bool
}

type backendScreen screen.Screen

func backendMain(realmain func(backendScreen)) {
	clipboard.Start()
	ibus.Start()

	driver.Main(func(s screen.Screen) {
		realmain(backendScreen(s))
	})
}

func backendEvents() <-chan any {
	in := make(chan any)

	go func() {
		for {
			event := Wnd.wnd.NextEvent()
			in <- event
			switch e := event.(type) {
			case lifecycle.Event:
				if e.To == lifecycle.StageDead {
					return
				}
			}
		}
	}()

	go func() {
		for ie := range ibus.Events {
			in <- ie
		}
	}()

	return FilterEvents(in, config.AltingList, config.KeyConversion)
}

func backendNewWindow(w *backendWindow, s backendScreen, width, height int, icon image.Image) error {
	w.screen = screen.Screen(s)
	var err error
	w.wnd, err = s.NewWindow(&screen.NewWindowOptions{Width: width, Height: height, Class: "Yacco", Icon: icon})
	return err
}

func (w *backendWindow) SetMoveCursor(move bool) {
	if move {
		w.wnd.SetCursor(screen.FleurCursor)
	} else {
		w.wnd.SetCursor(screen.NormalCursor)
	}
}

func (w *Window) WarpMouse(p image.Point) {
	w.wnd.WarpMouse(p)
}

func (w *Window) SetTitle(title string) {
	w.wnd.SetTitle(title)
}

func (w *Window) setupBuffer(sz image.Point) {
	var err error
	w.wndb, err = w.screen.NewBuffer(sz)
	util.Must(err, "Buffer allocation failed")
	w.img = image.NewRGBA(w.wndb.Bounds())
	w.bounds = w.wndb.Bounds()
}

func (w *Window) Close() {
	if w.wndb != nil {
		w.wndb.Release()
	}
	w.wnd.Release()
}

func (w *Window) backendUpload() {
	w.wnd.Upload(w.bounds.Min, w.wndb, w.bounds)
	w.wnd.Publish()
}

func (w *Window) cursorPositionForIbus() image.Rectangle {
	lp := w.TranslatePosition(w.lastWhere, true)
	var r image.Rectangle
	if lp.tagfr != nil {
		r = lp.tagfr.TickRect()
	} else if lp.sfr != nil {
		r = lp.sfr.Fr.TickRect()
	}
	x, y := w.wnd.AbsolutePosition()
	r.Min.X += x
	r.Min.Y += y
	r.Max.X += x
	r.Max.Y += y
	return r
}

func (w *backendWindow) backendRaise() {
	w.wnd.Raise()
}

func (w *backendWindow) backendDraw(r image.Rectangle, src image.Image, sp image.Point) {
	draw.Draw(w.wndb.RGBA(), r, src, sp, draw.Src)
}

func (w *Window) Resized(sz image.Point) {
	if sz.X == w.bounds.Dx() && sz.Y == w.bounds.Dy() {
		return
	}
	if sz.X <= w.wndb.Bounds().Dx() && sz.Y <= w.wndb.Bounds().Dy() {
		w.bounds = w.wndb.Bounds()
		w.bounds.Max.Y = w.bounds.Min.Y + sz.Y
		w.bounds.Max.X = w.bounds.Min.X + sz.X
		w.invalidRects = w.invalidRects[:0]
		w.RedrawHard()
		return
	}
	for w.uploaderIsRunning() {
		time.Sleep(20 * time.Millisecond)
	}
	w.invalidRects = w.invalidRects[:0]
	if w.wndb != nil {
		w.wndb.Release()
	}
	w.setupBuffer(sz)
	w.RedrawHard()
}

func (w *Window) backendUiEventLoop(ei any) {
	switch e := ei.(type) {
	case paint.Event:
		w.FlushImage()

	case lifecycle.Event:
		if e.From == lifecycle.StageFocused {
			ibus.Focused(false)
		}
		if e.To == lifecycle.StageFocused {
			ibus.Focused(true)
		}
		if e.To == lifecycle.StageDead {
			for w.uploaderIsRunning() {
				time.Sleep(20 * time.Millisecond)
			}
			w.Close()
			FsQuit()
		}

	case key.Event:
		switch e.Direction {
		case key.DirPress, key.DirNone:
			lp := w.TranslatePosition(w.lastWhere, true)
			if !ibus.ProcessKey(e, w.cursorPositionForIbus, &lp) {
				w.Type(lp, e)
			}
		}

	case ibus.Event:
		if e.Payload != nil {
			lp := e.Payload.(*LogicalPos)
			ec := lp.asExecContext(true)
			if ec.buf != nil {
				ech := ec.eventChan
				if e.Select {
					ech = nil
				}
				dochange := true
				if e.OldText != "" {
					if e.OldText != string(ec.buf.SelectionRunes(ec.fr.Sel)) {
						dochange = false
					}
				}
				if dochange {
					r := []rune(e.Text)
					ec.buf.Replace(r, &ec.fr.Sel, !e.Select, ech, util.EO_KBD)
					if e.Select {
						ec.fr.Sel.S -= len(r)
						ibus.SetCursorLocation(w.cursorPositionForIbus())
					}
					ec.br()
				}
			}
		}
	}
}

func (w *Window) clipboardSet(s string) {
	clipboard.Set(s)
}

func (w *Window) clipboardGetPrimary(f func(string)) {
	f(clipboard.GetPrimary())
}

func (w *Window) clipboardGet(f func(string)) {
	f(clipboard.Get())
}

func (w *Window) FlushImage(rects ...image.Rectangle) {
	if len(rects) == 0 {
		rects = append(rects, w.bounds)
	}

	w.invalidRects = append(w.invalidRects, rects...)

	if w.uploaderIsRunning() {
		return
	}

	rects = make([]image.Rectangle, 0, len(w.invalidRects))
	for i := range w.invalidRects {
		w.invalidRects[i] = w.bounds.Intersect(w.invalidRects[i])
		if w.invalidRects[i].Dx() <= 0 || w.invalidRects[i].Dy() <= 0 {
			continue
		}
		add := true
		for j := range rects {
			if w.invalidRects[i].In(rects[j]) {
				add = false
				break
			}
		}
		if add {
			rects = append(rects, w.invalidRects[i])
		}
	}
	w.invalidRects = w.invalidRects[:0]
	if len(rects) == 0 {
		return
	}
	drawTooltip, drawCompl := false, false
	for _, rect := range rects {
		if !rect.Intersect(Tooltip.R).Empty() {
			drawTooltip = Tooltip.Visible
		}
		if !rect.Intersect(Compl.R).Empty() {
			drawCompl = Compl.Visible
		}
		w.backendDraw(rect, w.img, rect.Min)
	}
	if drawTooltip {
		w.backendDraw(Tooltip.R, Tooltip.B, image.ZP)
	}
	if drawCompl {
		w.backendDraw(Compl.R, Compl.B, image.ZP)
	}
	w.uploaderRunning = true
	go w.upload()
}

func (w *Window) upload() {
	defer func() {
		w.uploadMutex.Lock()
		w.uploaderRunning = false
		w.uploadMutex.Unlock()
		// runs a check for outstanding redraw requests that were queued while we were uploading
		select {
		case sideChan <- func() { w.FlushImage(image.Rect(0, 0, 0, 0)) }:
		default:
		}
	}()
	w.backendUpload()
}

func (w *Window) uploaderIsRunning() bool {
	w.uploadMutex.Lock()
	defer w.uploadMutex.Unlock()
	return w.uploaderRunning
}

func backendMemdebug(sup *memdebugsup) {
	sup.add("\tBackend buffer", uintptr(len(Wnd.wndb.RGBA().Pix)*2))
	sup.add("\tInvalid Rectangles", uintptr(cap(Wnd.invalidRects)*8*4))
}

func backendName() string {
	return "shiny"
}

func (w *Window) backendIMEAllow(allow bool) {
}

func (w *Window) backendIMEReset(p image.Point) {
	ibus.Reset()
}
