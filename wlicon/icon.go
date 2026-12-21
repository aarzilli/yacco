//go:build linux

package wlicon

import (
	"image"
	"unsafe"

	"github.com/aarzilli/yacco/wlqueue"
	"golang.org/x/image/draw"
)

//go:generate sh -c "wayland-scanner client-header $(pkg-config --variable=pkgdatadir wayland-protocols)/staging/xdg-toplevel-icon/xdg-toplevel-icon-v1.xml xdg-toplevel-icon-v1-client-protocol.h"
//go:generate sh -c "wayland-scanner private-code $(pkg-config --variable=pkgdatadir wayland-protocols)/staging/xdg-toplevel-icon/xdg-toplevel-icon-v1.xml xdg-toplevel-icon-v1-protocol.c"

/*
#cgo pkg-config: wayland-client

#include "wlicon.h"
#include "xdg-toplevel-icon-v1-client-protocol.h"
*/
import "C"

// setupQueue is the queue passed to the last successful call to Setup. There
// is only ever one display per process, so one set of objects is enough.
var setupQueue *wlqueue.Queue

// Setup binds wl_shm and the toplevel icon manager on q and reports whether
// the compositor supports the xdg-toplevel-icon-v1 protocol. It does a
// roundtrip on q, which reads events from the connection: gio may need to be
// woken up afterwards to process the events it queued.
func Setup(q *wlqueue.Queue) bool {
	if q == nil {
		return false
	}
	q.Lock()
	defer q.Unlock()
	shm := q.Bind(unsafe.Pointer(&C.wl_shm_interface), 1)
	mgr := q.Bind(unsafe.Pointer(&C.xdg_toplevel_icon_manager_v1_interface), 1)
	if shm == nil || mgr == nil {
		return false
	}
	C.nucular_wl_icon_init((*C.struct_wl_display)(q.Display()), (*C.struct_wl_shm)(shm), (*C.struct_xdg_toplevel_icon_manager_v1)(mgr))
	if q.Roundtrip() != nil {
		return false
	}
	setupQueue = q
	return true
}

// SetIcon sets the icon of toplevel, a *xdg_toplevel, whose surface is
// surface, a *wl_surface. Does nothing unless Setup(q) succeeded.
func SetIcon(q *wlqueue.Queue, surface, toplevel unsafe.Pointer, icon image.Image) {
	if q == nil || q != setupQueue || surface == nil || toplevel == nil {
		return
	}
	q.Lock()
	defer q.Unlock()
	// Process updates to the preferred sizes queued by gio's reader.
	if q.DispatchPending() != nil {
		return
	}

	var sizes [16]C.int32_t
	n := int(C.nucular_wl_icon_sizes(&sizes[0], C.int(len(sizes))))

	size := pickSize(sizes[:n], icon.Bounds())
	if size <= 0 {
		return
	}

	pixels := iconPixels(icon, size)

	C.nucular_wl_icon_set((*C.struct_xdg_toplevel)(toplevel), (*C.struct_wl_surface)(surface), C.int32_t(size), unsafe.Pointer(&pixels[0]))
}

// pickSize returns the size of the square icon to send to the compositor:
// the smallest size preferred by the compositor that fits the icon, or the
// size of the icon itself if the compositor has no preference.
func pickSize(sizes []C.int32_t, bounds image.Rectangle) int {
	size := bounds.Dx()
	if bounds.Dy() > size {
		size = bounds.Dy()
	}

	best := 0
	for _, sz := range sizes {
		sz := int(sz)
		if sz <= 0 {
			continue
		}
		switch {
		case best == 0:
			best = sz
		case best < size: // any bigger size is an improvement
			if sz > best {
				best = sz
			}
		case sz >= size && sz < best:
			best = sz
		}
	}
	if best != 0 {
		return best
	}
	return size
}

// iconPixels scales icon to a size×size square, preserving its aspect ratio,
// and converts it to the ARGB8888 format expected by wl_shm (i.e. 32bit
// little endian 0xAARRGGBB with premultiplied alpha).
func iconPixels(icon image.Image, size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))

	bounds := icon.Bounds()
	w, h := bounds.Dx()*size, bounds.Dy()*size
	if bounds.Dx() > bounds.Dy() {
		w, h = w/bounds.Dx(), h/bounds.Dx()
	} else {
		w, h = w/bounds.Dy(), h/bounds.Dy()
	}
	r := image.Rect(0, 0, w, h).Add(image.Pt((size-w)/2, (size-h)/2))

	draw.BiLinear.Scale(img, r, icon, bounds, draw.Src, nil)

	// image.RGBA is premultiplied RGBA, swap the red and blue channels
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+2] = img.Pix[i+2], img.Pix[i]
	}

	return img.Pix
}
