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
#include "wlwarp.h"
*/
import "C"

import (
	"sync"
	"unsafe"
)

// Warper warps the pointer on surfaces of one Wayland display connection.
type Warper struct {
	mu sync.Mutex
	w  *C.struct_wlwarp
}

// New creates a Warper for display, a *wl_display. It shares the connection
// with its owner, but uses a private event queue. Returns nil on failure.
func New(display unsafe.Pointer) *Warper {
	w := C.wlwarp_new((*C.struct_wl_display)(display))
	if w == nil {
		return nil
	}
	return &Warper{w: w}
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
	w.mu.Lock()
	defer w.mu.Unlock()
	return C.wlwarp_warp(w.w, (*C.struct_wl_surface)(surface), C.int(x), C.int(y)) > 0
}
