//go:build linux

// Package wlprimary reads and sets the primary selection on Wayland using the
// zwp_primary_selection_unstable_v1 protocol.
//
// The protocol glue was generated with:
//
//	wayland-scanner client-header $(pkg-config --variable=pkgdatadir wayland-protocols)/unstable/primary-selection/primary-selection-unstable-v1.xml primary_selection.h
//	wayland-scanner private-code $(pkg-config --variable=pkgdatadir wayland-protocols)/unstable/primary-selection/primary-selection-unstable-v1.xml primary_selection.c
package wlprimary

/*
#cgo pkg-config: wayland-client
#include <stdlib.h>
#include "primary_selection.h"
#include "wlprimary.h"
*/
import "C"

import (
	"bytes"
	"errors"
	"io"
	"os"
	"runtime/cgo"
	"time"
	"unsafe"

	"github.com/aarzilli/yacco/wlqueue"
)

// readTimeout bounds the time a client owning the primary selection can take
// to send it.
const readTimeout = 5 * time.Second

// Primary is the primary selection of the seat of one Wayland display
// connection.
type Primary struct {
	q *wlqueue.Queue
	p *C.struct_wlprimary
	// content is the content of the primary selection set by Set, it is
	// only accessed holding the queue lock and never modified in place.
	content []byte
}

// New creates a Primary that uses q for its objects, and starts the
// dispatcher of q: other clients request our selection with events that must
// be handled even when we are not doing anything with the queue. It does a
// roundtrip on q, which reads events from the connection: gio may need to be
// woken up afterwards to process the events it queued. Returns nil if the
// compositor does not support the protocol.
func New(q *wlqueue.Queue) *Primary {
	if q == nil {
		return nil
	}
	q.Lock()
	defer q.Unlock()
	mgr := q.Bind(unsafe.Pointer(&C.zwp_primary_selection_device_manager_v1_interface), 1)
	if mgr == nil {
		return nil
	}
	seat := q.Bind(unsafe.Pointer(&C.wl_seat_interface), 1)
	if seat == nil {
		C.zwp_primary_selection_device_manager_v1_destroy((*C.struct_zwp_primary_selection_device_manager_v1)(mgr))
		return nil
	}
	p := &Primary{q: q}
	// The handle is never deleted: like the C side p lives as long as the
	// connection.
	h := cgo.NewHandle(p)
	p.p = C.wlprimary_new((*C.struct_wl_display)(q.Display()), (*C.struct_wl_seat)(seat), (*C.struct_zwp_primary_selection_device_manager_v1)(mgr), C.uintptr_t(h))
	if p.p == nil {
		h.Delete()
		return nil
	}
	// Receives the seat capabilities and the current selection, if we
	// have keyboard focus.
	q.Roundtrip()
	q.StartDispatcher()
	return p
}

// Set makes text the content of the primary selection.
func (p *Primary) Set(text string) {
	if p == nil {
		return
	}
	p.q.Lock()
	defer p.q.Unlock()
	p.content = []byte(text)
	C.wlprimary_set(p.p)
}

// Read returns a reader for the content of the primary selection, or nil if
// it is empty or not text. Reading can block until the owner of the selection
// sends it, up to a timeout: don't do it on a goroutine that must stay
// responsive.
func (p *Primary) Read() (io.ReadCloser, error) {
	if p == nil {
		return nil, nil
	}
	p.q.Lock()
	defer p.q.Unlock()
	if p.q.DispatchPending() != nil {
		return nil, errors.New("wayland display error")
	}
	if p.p.source != nil {
		// We own the selection, the dispatcher could not serve it to us
		// while we wait.
		return io.NopCloser(bytes.NewReader(p.content)), nil
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// The request duplicates the write end of the pipe, close ours so
	// that the reader sees EOF when the owner closes its own.
	defer w.Close()
	if C.wlprimary_receive(p.p, C.int(w.Fd())) < 0 {
		r.Close()
		return nil, nil
	}
	r.SetReadDeadline(time.Now().Add(readTimeout))
	return r, nil
}

// wlprimarySend is called by the source listener, with the queue lock held,
// when another client requests our selection: it writes the content to fd
// and closes it.
//
//export wlprimarySend
func wlprimarySend(h C.uintptr_t, fd C.int32_t) {
	p := cgo.Handle(h).Value().(*Primary)
	content := p.content
	f := os.NewFile(uintptr(fd), "primary selection")
	// The other client could be slow to read it.
	go func() {
		f.Write(content)
		f.Close()
	}()
}
