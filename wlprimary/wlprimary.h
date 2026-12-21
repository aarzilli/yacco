#include <stdint.h>
#include <wayland-client.h>

struct zwp_primary_selection_device_manager_v1;

// An offer received from the compositor, with the best text mime type it
// offers (NULL if none).
struct wlprimary_offer {
	struct zwp_primary_selection_offer_v1 *offer;
	const char *mime;
	int rank;
	struct wlprimary_offer *next;
};

struct wlprimary {
	struct wl_display *dpy;
	// handle is the cgo.Handle of the Go side, passed to wlprimarySend.
	uintptr_t handle;

	// keyboard and pointer are only used to track the serial of the
	// latest input event, needed to set the selection.
	struct wl_seat *seat;
	struct wl_keyboard *keyboard;
	struct wl_pointer *pointer;
	uint32_t serial;

	struct zwp_primary_selection_device_manager_v1 *mgr;
	struct zwp_primary_selection_device_v1 *dev;
	// offers lists the live offers, the current selection included.
	struct wlprimary_offer *offers;
	// selection is the current primary selection, NULL if empty or not
	// text.
	struct wlprimary_offer *selection;
	// source is the primary selection set by us, NULL if another client
	// replaced it.
	struct zwp_primary_selection_source_v1 *source;
};

struct wlprimary *wlprimary_new(struct wl_display *dpy, struct wl_seat *seat, struct zwp_primary_selection_device_manager_v1 *mgr, uintptr_t handle);
int wlprimary_receive(struct wlprimary *p, int fd);
void wlprimary_set(struct wlprimary *p);
