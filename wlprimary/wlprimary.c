//go:build linux

#include <limits.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <wayland-client.h>
#include "primary_selection.h"
#include "wlprimary.h"
#include "_cgo_export.h"

// All the objects used here live on a private event queue (see package
// wlqueue), the Go side dispatches it.

// Text mime types, in order of preference.
static const char *text_mimes[] = {
	"text/plain;charset=utf-8",
	"UTF8_STRING",
	"text/plain",
	"TEXT",
	"STRING",
};

#define NUM_TEXT_MIMES (sizeof(text_mimes) / sizeof(text_mimes[0]))

// Input serial tracking. The seat is bound at version 1, so only version 1
// events are ever sent.

static void keyboard_keymap(void *data, struct wl_keyboard *k, uint32_t format, int32_t fd, uint32_t size) {
	close(fd);
}

static void keyboard_enter(void *data, struct wl_keyboard *k, uint32_t serial, struct wl_surface *surf, struct wl_array *keys) {
	struct wlprimary *p = data;
	p->serial = serial;
}

static void keyboard_leave(void *data, struct wl_keyboard *k, uint32_t serial, struct wl_surface *surf) {}

static void keyboard_key(void *data, struct wl_keyboard *k, uint32_t serial, uint32_t time, uint32_t key, uint32_t state) {
	struct wlprimary *p = data;
	p->serial = serial;
}

static void keyboard_modifiers(void *data, struct wl_keyboard *k, uint32_t serial, uint32_t depressed, uint32_t latched, uint32_t locked, uint32_t group) {}

static const struct wl_keyboard_listener keyboard_listener = {
	.keymap = keyboard_keymap,
	.enter = keyboard_enter,
	.leave = keyboard_leave,
	.key = keyboard_key,
	.modifiers = keyboard_modifiers,
};

static void pointer_enter(void *data, struct wl_pointer *ptr, uint32_t serial, struct wl_surface *surf, wl_fixed_t x, wl_fixed_t y) {
	struct wlprimary *p = data;
	p->serial = serial;
}

static void pointer_leave(void *data, struct wl_pointer *ptr, uint32_t serial, struct wl_surface *surf) {}
static void pointer_motion(void *data, struct wl_pointer *ptr, uint32_t time, wl_fixed_t x, wl_fixed_t y) {}

static void pointer_button(void *data, struct wl_pointer *ptr, uint32_t serial, uint32_t time, uint32_t button, uint32_t state) {
	struct wlprimary *p = data;
	p->serial = serial;
}

static void pointer_axis(void *data, struct wl_pointer *ptr, uint32_t time, uint32_t axis, wl_fixed_t value) {}

static const struct wl_pointer_listener pointer_listener = {
	.enter = pointer_enter,
	.leave = pointer_leave,
	.motion = pointer_motion,
	.button = pointer_button,
	.axis = pointer_axis,
};

static void seat_capabilities(void *data, struct wl_seat *seat, uint32_t caps) {
	struct wlprimary *p = data;

	int has = (caps & WL_SEAT_CAPABILITY_KEYBOARD) != 0;
	if (has && p->keyboard == NULL) {
		p->keyboard = wl_seat_get_keyboard(seat);
		wl_keyboard_add_listener(p->keyboard, &keyboard_listener, p);
	} else if (!has && p->keyboard != NULL) {
		wl_keyboard_destroy(p->keyboard);
		p->keyboard = NULL;
	}

	has = (caps & WL_SEAT_CAPABILITY_POINTER) != 0;
	if (has && p->pointer == NULL) {
		p->pointer = wl_seat_get_pointer(seat);
		wl_pointer_add_listener(p->pointer, &pointer_listener, p);
	} else if (!has && p->pointer != NULL) {
		wl_pointer_destroy(p->pointer);
		p->pointer = NULL;
	}
}

static void seat_name(void *data, struct wl_seat *seat, const char *name) {}

static const struct wl_seat_listener seat_listener = {
	.capabilities = seat_capabilities,
	.name = seat_name,
};

// Offers made by other clients (or by us, through the compositor).

static void offer_offer(void *data, struct zwp_primary_selection_offer_v1 *offer, const char *mime) {
	struct wlprimary_offer *o = data;
	for (int i = 0; i < NUM_TEXT_MIMES && i < o->rank; i++) {
		if (strcmp(mime, text_mimes[i]) == 0) {
			o->mime = text_mimes[i];
			o->rank = i;
			return;
		}
	}
}

static const struct zwp_primary_selection_offer_v1_listener offer_listener = {
	.offer = offer_offer,
};

static void device_data_offer(void *data, struct zwp_primary_selection_device_v1 *dev, struct zwp_primary_selection_offer_v1 *offer) {
	struct wlprimary *p = data;
	struct wlprimary_offer *o = calloc(1, sizeof(struct wlprimary_offer));
	if (o == NULL) {
		zwp_primary_selection_offer_v1_destroy(offer);
		return;
	}
	o->offer = offer;
	o->rank = INT_MAX;
	o->next = p->offers;
	p->offers = o;
	zwp_primary_selection_offer_v1_add_listener(offer, &offer_listener, o);
}

static void device_selection(void *data, struct zwp_primary_selection_device_v1 *dev, struct zwp_primary_selection_offer_v1 *offer) {
	struct wlprimary *p = data;
	// Only the new selection is still useful, destroy every other offer.
	p->selection = NULL;
	struct wlprimary_offer **link = &p->offers;
	while (*link != NULL) {
		struct wlprimary_offer *o = *link;
		if (offer != NULL && o->offer == offer) {
			if (o->mime != NULL) {
				p->selection = o;
			}
			link = &o->next;
			continue;
		}
		*link = o->next;
		zwp_primary_selection_offer_v1_destroy(o->offer);
		free(o);
	}
}

static const struct zwp_primary_selection_device_v1_listener device_listener = {
	.data_offer = device_data_offer,
	.selection = device_selection,
};

// Our own selection.

static void source_send(void *data, struct zwp_primary_selection_source_v1 *source, const char *mime, int32_t fd) {
	struct wlprimary *p = data;
	// Writes the content and closes fd, without blocking.
	wlprimarySend(p->handle, fd);
}

static void source_cancelled(void *data, struct zwp_primary_selection_source_v1 *source) {
	struct wlprimary *p = data;
	if (p->source == source) {
		p->source = NULL;
	}
	zwp_primary_selection_source_v1_destroy(source);
}

static const struct zwp_primary_selection_source_v1_listener source_listener = {
	.send = source_send,
	.cancelled = source_cancelled,
};

struct wlprimary *wlprimary_new(struct wl_display *dpy, struct wl_seat *seat, struct zwp_primary_selection_device_manager_v1 *mgr, uintptr_t handle) {
	struct wlprimary *p = calloc(1, sizeof(struct wlprimary));
	if (p == NULL) {
		return NULL;
	}
	p->dpy = dpy;
	p->handle = handle;
	p->seat = seat;
	p->mgr = mgr;
	wl_seat_add_listener(seat, &seat_listener, p);
	p->dev = zwp_primary_selection_device_manager_v1_get_device(mgr, seat);
	zwp_primary_selection_device_v1_add_listener(p->dev, &device_listener, p);
	return p;
}

// wlprimary_receive asks the owner of the primary selection to write it to
// fd. Returns -1 if the primary selection is empty or not text.
int wlprimary_receive(struct wlprimary *p, int fd) {
	if (p->selection == NULL) {
		return -1;
	}
	zwp_primary_selection_offer_v1_receive(p->selection->offer, p->selection->mime, fd);
	wl_display_flush(p->dpy);
	return 0;
}

// wlprimary_set makes us the owner of the primary selection, its content is
// supplied by wlprimarySend.
void wlprimary_set(struct wlprimary *p) {
	struct zwp_primary_selection_source_v1 *old = p->source;
	p->source = zwp_primary_selection_device_manager_v1_create_source(p->mgr);
	zwp_primary_selection_source_v1_add_listener(p->source, &source_listener, p);
	for (int i = 0; i < NUM_TEXT_MIMES; i++) {
		zwp_primary_selection_source_v1_offer(p->source, text_mimes[i]);
	}
	zwp_primary_selection_device_v1_set_selection(p->dev, p->source, p->serial);
	// destroyed after it has been replaced, so that the selection is never
	// cleared in between
	if (old != NULL) {
		zwp_primary_selection_source_v1_destroy(old);
	}
	wl_display_flush(p->dpy);
}
