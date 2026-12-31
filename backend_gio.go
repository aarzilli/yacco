//go:build gio

package main

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	iclipboard "github.com/aarzilli/yacco/clipboard"
	"github.com/aarzilli/yacco/textframe"
	"github.com/aarzilli/yacco/util"
	"github.com/aarzilli/yacco/wlicon"
	"github.com/aarzilli/yacco/wlprimary"
	"github.com/aarzilli/yacco/wlqueue"
	"github.com/aarzilli/yacco/wlwarp"

	"gioui.org/app"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	mkey "golang.org/x/mobile/event/key"
	"golang.org/x/mobile/event/mouse"
	"golang.org/x/mobile/event/size"
)

/*
#cgo LDFLAGS: -lX11
#include <stdlib.h>
#include <X11/Xlib.h>
#include <X11/Xatom.h>

static Atom cardinalAtom() { return XA_CARDINAL; }
*/
import "C"

type backendWindow struct {
	w    *app.Window
	ops  op.Ops
	btns pointer.Buttons

	canInvalidate  atomic.Bool
	lastIMESel     key.SelectionCmd // protected by eventSourceMu
	imeAllowed     bool
	lastSnippet    string
	clipboardTgt   func(string)
	moveCursor     bool
	viewEvent      app.ViewEvent
	focused        bool
	focusedTime    time.Time
	pxPerDp        float32
	delayedIcon    image.Image
	residualScroll float32
	dcf            doubleClickFilter

	// eventSourceMu protects eventSource, lastIMESel and, while eventSource
	// is set, all accesses to gio's input router, which isn't safe for
	// concurrent use. It must not be held while sending events to the main
	// goroutine.
	eventSourceMu sync.Mutex
	eventSource   *input.Source

	// Wayland objects outside of gio, set up by wlSetup.
	wlOnce    sync.Once
	wlQueue   *wlqueue.Queue
	wlWarper  *wlwarp.Warper
	wlPrimary *wlprimary.Primary
	wlUIScale float32
}

type backendScreen struct{}

func backendMain(realmain func(backendScreen)) {
	go realmain(struct{}{})
	app.Main()
}

func backendNewWindow(w *backendWindow, s backendScreen, width, height int, icon image.Image) error {
	w.w = new(app.Window)
	w.w.Option(app.Title("Yacco"), func(u unit.Metric, cfg *app.Config) {
		cfg.Size = image.Point{
			X: width,
			Y: height,
		}
	})
	w.canInvalidate.Store(true)
	w.delayedIcon = icon
	return nil
}

func (w *backendWindow) SetTitle(title string) {
	w.w.Option(app.Title(title))
}

func (w *backendWindow) WarpMouse(p image.Point) {
	switch ve := w.viewEvent.(type) {
	case app.X11ViewEvent:
		dpy := (*C.Display)(ve.Display)

		var fw C.Window
		var rtr C.int
		C.XGetInputFocus(dpy, &fw, &rtr)
		if fw != C.Window(ve.Window) {
			return
		}
		screenRoot := C.XDefaultRootWindow(dpy)
		var tx, ty C.int
		C.XTranslateCoordinates(dpy, C.Window(ve.Window), screenRoot, C.int(p.X), C.int(p.Y),
			&tx, &ty, &fw)

		C.XWarpPointer(dpy,
			0,          // src_w
			screenRoot, //dst_w
			0, 0, 0, 0,
			tx, ty)

		C.XSync(dpy, C.False)

	case app.WaylandViewEvent:
		if !ve.Valid() {
			return
		}
		w.wlSetup(ve)
		if !w.wlWarper.Available() {
			return
		}
		// Gio uses an integer buffer scale on wayland, p is in buffer pixels
		// and the warp wants surface coordinates.
		scale := 1
		if w.pxPerDp > 0 && w.wlUIScale > 0 {
			scale = max(1, int(math.Round(float64(w.pxPerDp/w.wlUIScale))))
		}
		w.wlWarper.Warp(ve.Surface, p.X/scale, p.Y/scale)
	}
}

// wlSetup creates, the first time it is called, the private event queue on
// gio's connection used for the protocols gio does not support, and sets up
// those protocols. It is called from both gio's event goroutine and the main
// goroutine.
func (w *backendWindow) wlSetup(ve app.WaylandViewEvent) {
	w.wlOnce.Do(func() {
		w.wlQueue = wlqueue.New(ve.Display)
		wlicon.Setup(w.wlQueue)
		w.wlWarper = wlwarp.New(w.wlQueue)
		w.wlPrimary = wlprimary.New(w.wlQueue)
		w.wlUIScale = waylandDetectUIScale()
		// The roundtrips done above read gio's events from the connection
		// without waking it up: make sure it processes them.
		w.w.Invalidate()
	})
}

// waylandDetectUIScale must match detectUIScale in gioui.org/app/os_wayland.go,
// gio sets PxPerDp to detectUIScale() * buffer scale.
func waylandDetectUIScale() float32 {
	out, err := exec.Command("gsettings", "get", "org.gnome.desktop.interface", "text-scaling-factor").Output()
	if err != nil {
		return 1.0
	}
	scale, err := strconv.ParseFloat(string(bytes.TrimSpace(out)), 32)
	if err != nil {
		return 1.0
	}
	return float32(scale)
}

func (w *Window) backendBufferSize() int {
	return 0
}

func (w *Window) setupBuffer(sz image.Point) {
	w.bounds = image.Rect(0, 0, sz.X, sz.Y)
	w.img = image.NewRGBA(w.bounds)
}

func (w *Window) FlushImage(rects ...image.Rectangle) {
	if w.canInvalidate.Load() {
		w.w.Invalidate()
	}
}

const flushImageFrameTimeout = 100 * time.Millisecond

func (w *Window) Close() {
	w.w.Perform(system.ActionClose)
}

func (w *backendWindow) SetMoveCursor(move bool) {
	w.moveCursor = move
}

func (w *Window) Resized(sz image.Point) {
	w.RedrawHard()
}

func (w *backendWindow) backendRaise() {
	w.w.Perform(system.ActionRaise)
}

const eventTag = "eventag"

func backendEvents() <-chan any {
	in := make(chan any)

	go func() {
		for {
			switch e := Wnd.w.Event().(type) {
			case app.DestroyEvent:
				FsQuit()
				return
			case app.FrameEvent:
				Wnd.canInvalidate.Store(false)
				Wnd.pxPerDp = e.Metric.PxPerDp
				if e.Size != Wnd.bounds.Max {
					if e.Size.X <= Wnd.img.Bounds().Max.X && e.Size.Y <= Wnd.img.Bounds().Max.Y {
						Wnd.bounds.Max.X = e.Size.X
						Wnd.bounds.Max.Y = e.Size.Y
					} else {
						Wnd.bounds.Max = e.Size
						Wnd.img = image.NewRGBA(Wnd.bounds)
					}
					in <- size.Event{WidthPx: e.Size.X, HeightPx: e.Size.Y}
				}

				updateIME := false

				Wnd.setEventSource(&e.Source)

				var moveEvent *pointer.Event

				for {
					e, ok := Wnd.nextSourceEvent(
						pointer.Filter{
							Target:  eventTag,
							Kinds:   pointer.Cancel | pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Enter | pointer.Leave | pointer.Scroll,
							ScrollX: pointer.ScrollRange{Min: math.MinInt, Max: math.MaxInt},
							ScrollY: pointer.ScrollRange{Min: math.MinInt, Max: math.MaxInt},
						},
						key.Filter{
							Focus:    eventTag,
							Name:     "",
							Optional: key.ModCtrl | key.ModCommand | key.ModShift | key.ModAlt | key.ModSuper,
						},
						key.Filter{
							Focus:    eventTag,
							Name:     "Tab",
							Optional: key.ModCtrl | key.ModCommand | key.ModShift | key.ModAlt | key.ModSuper,
						},
						key.FocusFilter{
							Target: eventTag,
						},
						transfer.TargetFilter{
							Target: eventTag,
							Type:   "application/text",
						},
					)

					if !ok {
						break
					}
					switch e := e.(type) {
					case pointer.Event:
						if e.Kind != pointer.Move {
							updateIME = true
							if moveEvent != nil {
								Wnd.pointerEvent(moveEvent, in)
								moveEvent = nil
							}
							Wnd.pointerEvent(&e, in)
						} else {
							moveEvent = &e
						}
					default:
						updateIME = true
						in <- e
					}
				}

				if moveEvent != nil {
					Wnd.pointerEvent(moveEvent, in)
					moveEvent = nil
				}

				wait := make(chan struct{})
				in <- util.NewRunnable(func() {
					close(wait)
				})
				<-wait
				Wnd.canInvalidate.Store(true)
				if updateIME {
					Wnd.backendIMEUpdateSelection()
				}
				Wnd.setEventSource(nil)

				Wnd.dodraw(e.Source, e.Size)
				e.Frame(&Wnd.ops)

				if Wnd.delayedIcon != nil {
					Wnd.setIcon(Wnd.delayedIcon)
					Wnd.delayedIcon = nil
					Wnd.w.Invalidate()
				}

			case app.ViewEvent:
				Wnd.viewEvent = e
				if x11ve, ok := e.(app.X11ViewEvent); ok && x11ve.Valid() {
					iclipboard.Start()
				}
			case app.ConfigEvent:
				if Wnd.focused != e.Config.Focused {
					Wnd.focused = e.Config.Focused
					if Wnd.focused {
						Wnd.focusedTime = time.Now()
					}
				}
			}
		}
	}()

	return in
}

func (w *backendWindow) setEventSource(source *input.Source) {
	w.eventSourceMu.Lock()
	defer w.eventSourceMu.Unlock()
	w.eventSource = source
}

// nextSourceEvent returns the next event of eventSource matching filters.
func (w *backendWindow) nextSourceEvent(filters ...event.Filter) (event.Event, bool) {
	w.eventSourceMu.Lock()
	defer w.eventSourceMu.Unlock()
	return w.eventSource.Event(filters...)
}

// executeCmd executes cmd on eventSource, it does nothing if we aren't
// processing the events of a frame.
func (w *backendWindow) executeCmd(cmd input.Command) {
	w.eventSourceMu.Lock()
	defer w.eventSourceMu.Unlock()
	if w.eventSource != nil {
		w.eventSource.Execute(cmd)
	}
}

func (w *Window) dodraw(source input.Source, size image.Point) {
	ops := &w.ops
	ops.Reset()

	if w.moveCursor {
		pointer.CursorAllScroll.Add(ops)
	}

	areaStack := clip.Rect(image.Rectangle{Max: size}).Push(ops)
	source.Execute(key.FocusCmd{Tag: eventTag})
	event.Op(ops, eventTag)
	areaStack.Pop()

	paint.NewImageOp(w.img).Add(ops)
	stack2 := clip.Rect{image.Point{0, 0}, w.bounds.Max}.Push(ops)
	paint.PaintOp{}.Add(ops)
	stack2.Pop()

	drawPopup := func(p *Popup) {
		paint.NewImageOp(p.B).Add(ops)
		stack2 := clip.Rect{p.R.Min, p.R.Max}.Push(ops)
		stack := op.Offset(p.R.Min).Push(ops)
		paint.PaintOp{}.Add(ops)
		stack.Pop()
		stack2.Pop()
	}

	if Tooltip.Visible {
		drawPopup(&Tooltip)
	}
	if Compl.Visible {
		drawPopup(&Compl)
	}
}

func (w *backendWindow) pointerEvent(e *pointer.Event, in chan<- any) {
	var me mouse.Event
	me.X = e.Position.X
	me.Y = e.Position.Y

	switch e.Kind {
	case pointer.Release:
		me.Direction = mouse.DirRelease
	case pointer.Press:
		me.Direction = mouse.DirPress
	case pointer.Move, pointer.Drag:
		me.Direction = mouse.DirNone
	case pointer.Scroll:
		me.Direction = mouse.DirStep
	default:
		return
	}

	me.Modifiers = gio2mobileModifiers(e.Modifiers)

	btns := e.Buttons
	if e.Kind == pointer.Release {
		btns = w.btns
	}
	w.btns = e.Buttons

	sendButton := func(btn mouse.Button) {
		me.Button = btn
		in <- me
		if me.Direction == mouse.DirPress {
			in <- w.dcf.mouseDown(me)
		}
	}

	if btns.Contain(pointer.ButtonPrimary) {
		sendButton(mouse.ButtonLeft)
	}

	if btns.Contain(pointer.ButtonTertiary) {
		sendButton(mouse.ButtonMiddle)
	}

	if btns.Contain(pointer.ButtonSecondary) {
		sendButton(mouse.ButtonRight)
	}

	if e.Kind == pointer.Move && e.Buttons == 0 {
		in <- me
	}

	if e.Scroll.Y != 0 {
		scrollFactor := float32(5)
		if _, ok := w.viewEvent.(app.WaylandViewEvent); ok {
			scrollFactor = 50
		}
		scrolly := e.Scroll.Y + w.residualScroll
		intscroll := int(scrolly / scrollFactor)
		if intscroll != 0 {
			in <- util.WheelEvent{
				Where: image.Point{int(e.Position.X), int(e.Position.Y)},
				Count: intscroll,
			}
		}
		w.residualScroll = scrolly - float32(intscroll)*scrollFactor
	}
}

func gio2mobileModifiers(imod key.Modifiers) mkey.Modifiers {
	var mod mkey.Modifiers
	if imod.Contain(key.ModCommand) {
		mod |= mkey.ModMeta
	}
	if imod.Contain(key.ModCtrl) {
		mod |= mkey.ModControl
	}
	if imod.Contain(key.ModAlt) {
		mod |= mkey.ModAlt
	}
	if imod.Contain(key.ModSuper) {
		mod |= mkey.ModMeta
	}
	if imod.Contain(key.ModShift) {
		mod |= mkey.ModShift
	}
	return mod
}

func (w *Window) backendUiEventLoop(ei any) {
	switch e := ei.(type) {
	case key.EditEvent:
		lp := w.TranslatePosition(w.lastWhere, true)
		ec := lp.asExecContext(true)
		if ec.buf != nil {
			if ec.ed.canDoIME() {
				ec.fr.Sel.S = e.Range.Start
				ec.fr.Sel.E = e.Range.End
				ec.buf.FixSel(&ec.fr.Sel)
			}
			l := ec.fr.Sel.E - ec.fr.Sel.S
			ec.buf.Replace([]rune(e.Text), &ec.fr.Sel, false, ec.eventChan, util.EO_KBD)
			ec.br()
			if l == 0 {
				Compl.Start(ec, 0)
			}
		}
	case key.SelectionEvent:
		lp := w.TranslatePosition(w.lastWhere, true)
		ec := lp.asExecContext(true)
		if ec.buf != nil && ec.ed.canDoIME() {
			ec.fr.Sel.S = e.Start
			ec.fr.Sel.E = e.End
			ec.br()
		}
	case key.FocusEvent:
		if e.Focus {
			w.executeCmd(key.SoftKeyboardCmd{Show: w.imeAllowed})
		}
	case key.SnippetEvent:
		lp := w.TranslatePosition(w.lastWhere, true)
		ec := lp.asExecContext(true)
		if ec.fr != nil {
			w.backendIMEUpdateSnippet(&ec, util.Sel{e.Start, e.End})
		}
	case key.Event:
		if e.State == key.Press {
			if !w.focused || time.Since(w.focusedTime) < 150*time.Millisecond {
				return
			}
			lp := w.TranslatePosition(w.lastWhere, true)
			w.Type(lp, gio2mobileKey(e))
		}
	case transfer.DataEvent:
		b, err := io.ReadAll(e.Open())
		if w.clipboardTgt != nil && err == nil {
			w.clipboardTgt(string(b))
			w.clipboardTgt = nil
		}
	}
}

func gio2mobileKey(e key.Event) mkey.Event {
	mod := gio2mobileModifiers(e.Modifiers)
	var r rune
	if mod&^mkey.ModShift != 0 && len([]rune(strings.ToLower(string(e.Name)))) == 1 {
		r = []rune(strings.ToLower(string(e.Name)))[0]
	}
	code := runeToCode[string(e.Name)]
	if mod == mkey.ModControl && code == mkey.CodeSpacebar {
		mod = 0
		code = mkey.CodeReturnEnter
	}
	return mkey.Event{
		Rune:      r,
		Code:      code,
		Modifiers: mod,
		Direction: mkey.DirRelease,
	}
}

var runeToCode = map[string]mkey.Code{}

func init() {
	for i := byte('a'); i <= 'z'; i++ {
		c := mkey.Code((i - 'a') + 4)
		runeToCode[string([]byte{i})] = c
		runeToCode[string([]byte{i - 0x20})] = c
	}

	runeToCode["\t"] = mkey.CodeTab
	runeToCode[" "] = mkey.CodeSpacebar
	runeToCode[string(key.NameSpace)] = mkey.CodeSpacebar
	runeToCode["-"] = mkey.CodeHyphenMinus
	runeToCode["="] = mkey.CodeEqualSign
	runeToCode["["] = mkey.CodeLeftSquareBracket
	runeToCode["]"] = mkey.CodeRightSquareBracket
	runeToCode["\\"] = mkey.CodeBackslash
	runeToCode[";"] = mkey.CodeSemicolon
	runeToCode["\""] = mkey.CodeApostrophe
	runeToCode["`"] = mkey.CodeGraveAccent
	runeToCode[","] = mkey.CodeComma
	runeToCode["."] = mkey.CodeFullStop
	runeToCode["/"] = mkey.CodeSlash

	runeToCode[string(key.NameLeftArrow)] = mkey.CodeLeftArrow
	runeToCode[string(key.NameRightArrow)] = mkey.CodeRightArrow
	runeToCode[string(key.NameUpArrow)] = mkey.CodeUpArrow
	runeToCode[string(key.NameDownArrow)] = mkey.CodeDownArrow
	runeToCode[string(key.NameReturn)] = mkey.CodeReturnEnter
	runeToCode[string(key.NameEnter)] = mkey.CodeReturnEnter
	runeToCode[string(key.NameEscape)] = mkey.CodeEscape
	runeToCode[string(key.NameHome)] = mkey.CodeHome
	runeToCode[string(key.NameEnd)] = mkey.CodeEnd
	runeToCode[string(key.NameDeleteBackward)] = mkey.CodeDeleteBackspace
	runeToCode[string(key.NameDeleteForward)] = mkey.CodeDeleteForward
	runeToCode[string(key.NamePageUp)] = mkey.CodePageUp
	runeToCode[string(key.NamePageDown)] = mkey.CodePageDown
	runeToCode[string(key.NameTab)] = mkey.CodeTab

	runeToCode["F1"] = mkey.CodeF1
	runeToCode["F2"] = mkey.CodeF2
	runeToCode["F3"] = mkey.CodeF3
	runeToCode["F4"] = mkey.CodeF4
	runeToCode["F5"] = mkey.CodeF5
	runeToCode["F6"] = mkey.CodeF6
	runeToCode["F7"] = mkey.CodeF7
	runeToCode["F8"] = mkey.CodeF8
	runeToCode["F9"] = mkey.CodeF9
	runeToCode["F10"] = mkey.CodeF10
	runeToCode["F11"] = mkey.CodeF11
	runeToCode["F12"] = mkey.CodeF12
}

func (w *Window) backendIMEUpdateSelection() {
	lp := w.TranslatePosition(w.lastWhere, true)
	var fr *textframe.Frame
	if lp.tagfr != nil {
		fr = lp.tagfr
	} else if lp.sfr != nil {
		fr = &lp.sfr.Fr
	}
	var imeSel key.SelectionCmd
	imeSel.Tag = eventTag
	if fr != nil {
		r := fr.TickRect()
		imeSel.Range.Start = fr.Sel.S
		imeSel.Range.End = fr.Sel.E
		fm := fr.Font.Metrics()
		imeSel.Pos.X = float32(r.Max.X)
		imeSel.Pos.Y = float32(r.Max.Y)
		imeSel.Caret.Ascent = float32(fm.Ascent.Floor())
		imeSel.Caret.Descent = float32(fm.Descent.Floor())
		imeSel.CompositionBounds = fr.R
	}
	w.eventSourceMu.Lock()
	defer w.eventSourceMu.Unlock()
	if w.eventSource != nil && w.lastIMESel != imeSel {
		w.eventSource.Execute(imeSel)
		w.lastIMESel = imeSel
	}
}

func (w *Window) backendIMEAllow(allow bool) {
	if allow == w.imeAllowed {
		return
	}
	w.imeAllowed = allow
	w.executeCmd(key.SoftKeyboardCmd{Show: w.imeAllowed})
}

func (w *Window) backendIMEUpdateSnippet(ec *ExecContext, sel util.Sel) {
	if ec.buf != nil {
		ec.buf.FixSel(&sel)
		text := string(ec.buf.SelectionRunes(sel))
		snip := key.Snippet{key.Range{sel.S, sel.E}, text}
		w.executeCmd(key.SnippetCmd{eventTag, snip})
	}
}

func (w *Window) backendIMEReset(p image.Point) {
	w.backendIMEUpdateSelection()
	lp := w.TranslatePosition(p, true)
	ec := lp.asExecContext(true)
	if ec.buf != nil && ec.fr != nil {
		w.backendIMEUpdateSnippet(&ec, ec.fr.Sel)
	}
}

func (w *Window) clipboardSet(text string) {
	func() {
		w.eventSourceMu.Lock()
		defer w.eventSourceMu.Unlock()
		if w.eventSource != nil {
			w.eventSource.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
		}
	}()
	w.w.Invalidate()
	// On X11 gio sets the primary selection too.
	if ve, ok := w.viewEvent.(app.WaylandViewEvent); ok && ve.Valid() {
		w.wlSetup(ve)
		w.wlPrimary.Set(text)
	}
}

func (w *Window) clipboardGetPrimary(f func(string)) {
	switch ve := w.viewEvent.(type) {
	case app.X11ViewEvent:
		if ve.Valid() {
			f(iclipboard.GetPrimary())
		}
	case app.WaylandViewEvent:
		if !ve.Valid() {
			return
		}
		w.wlSetup(ve)
		r, err := w.wlPrimary.Read()
		if r == nil || err != nil {
			return
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		if err != nil {
			return
		}
		f(string(b))
	}
}

func (w *Window) clipboardGet(f func(string)) {
	w.clipboardTgt = f
	func() {
		w.eventSourceMu.Lock()
		defer w.eventSourceMu.Unlock()
		w.eventSource.Execute(clipboard.ReadCmd{eventTag})
	}()
	w.w.Invalidate()
}

func backendMemdebug(sup *memdebugsup) {
	sup.add("\tBackend buffer", uintptr(len(Wnd.img.Pix)*2))
}

func backendName() string {
	var vet string = "unknown"
	if Wnd.viewEvent != nil {
		vet = fmt.Sprintf("%T", Wnd.viewEvent)
		const app = "app."
		const viewevent = "ViewEvent"
		if strings.HasPrefix(vet, app) {
			vet = vet[len(app):]
		}
		if strings.HasSuffix(vet, viewevent) {
			vet = vet[:len(vet)-len(viewevent)]
		}
	}
	return "gio connected through " + vet
}

func (w *backendWindow) setIcon(icon image.Image) {
	if w.viewEvent == nil {
		return
	}

	switch ve := w.viewEvent.(type) {
	case app.X11ViewEvent:
		x11SetIcon(ve.Display, ve.Window, icon)
	case app.WaylandViewEvent:
		if !ve.Valid() {
			return
		}
		w.wlSetup(ve)
		wlicon.SetIcon(w.wlQueue, ve.Surface, ve.Toplevel, icon)
	}
}

func x11SetIcon(dpy unsafe.Pointer, w uintptr, icon image.Image) {
	bounds := icon.Bounds()
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return
	}

	data := make([]C.long, 0, 2+bounds.Dx()*bounds.Dy())
	data = append(data, C.long(bounds.Dx()), C.long(bounds.Dy()))

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := icon.At(x, y).RGBA()
			data = append(data, C.long(a/256)<<24|C.long(r/256)<<16|C.long(g/256)<<8|C.long(b/256))
		}
	}

	name := C.CString("_NET_WM_ICON")
	defer C.free(unsafe.Pointer(name))

	d := (*C.Display)(dpy)
	prop := C.XInternAtom(d, name, C.False)
	if prop == C.None {
		return
	}

	C.XChangeProperty(d, C.Window(w), prop, C.cardinalAtom(), 32, C.PropModeReplace, (*C.uchar)(unsafe.Pointer(&data[0])), C.int(len(data)))
	C.XFlush(d)
}
