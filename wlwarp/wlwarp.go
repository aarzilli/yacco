//go:build linux && !android

// Package wlwarp moves the mouse pointer on Wayland using the
// wp_pointer_warp_v1 protocol.
//
// The protocol glue was generated with:
//
//	wayland-scanner client-header /usr/share/wayland-protocols/staging/pointer-warp/pointer-warp-v1.xml pointer_warp.h
//	wayland-scanner private-code /usr/share/wayland-protocols/staging/pointer-warp/pointer-warp-v1.xml pointer_warp.c
package wlwarp

/*
#cgo pkg-config: wayland-client
#include <stdlib.h>
#include "pointer_warp.h"
#include "wlwarp.h"
*/
import "C"

import (
	"unsafe"

	"github.com/aarzilli/yacco/wlqueue"
)

// Warper warps the pointer on surfaces of one Wayland display connection.
type Warper struct {
	q *wlqueue.Queue
	w *C.struct_wlwarp
}

// New creates a Warper that uses q for its objects. It does a roundtrip on
// q, which reads events from the connection: gio may need to be woken up
// afterwards to process the events it queued. Returns nil on failure.
func New(q *wlqueue.Queue) *Warper {
	if q == nil {
		return nil
	}
	q.Lock()
	defer q.Unlock()
	seat := q.Bind(unsafe.Pointer(&C.wl_seat_interface), 1)
	warp := q.Bind(unsafe.Pointer(&C.wp_pointer_warp_v1_interface), 1)
	w := C.wlwarp_new((*C.struct_wl_display)(q.Display()), (*C.struct_wl_seat)(seat), (*C.struct_wp_pointer_warp_v1)(warp))
	if w == nil {
		return nil
	}
	// Receives the seat capabilities and, if the pointer is already inside a
	// surface, its enter event.
	q.Roundtrip()
	return &Warper{q: q, w: w}
}

// Available reports whether the compositor supports wp_pointer_warp_v1.
func (w *Warper) Available() bool {
	return w != nil && C.wlwarp_available(w.w) != 0
}

// Warp moves the pointer to (x, y), in surface-local coordinates, of
// surface, a *wl_surface. It does nothing unless the pointer is inside
// surface. Reports whether the request was sent.
func (w *Warper) Warp(surface unsafe.Pointer, x, y int) bool {
	if w == nil {
		return false
	}
	w.q.Lock()
	defer w.q.Unlock()
	// Process the events that gio's reader already queued for us.
	if w.q.DispatchPending() != nil {
		return false
	}
	return C.wlwarp_warp(w.w, (*C.struct_wl_surface)(surface), C.int(x), C.int(y)) > 0
}
