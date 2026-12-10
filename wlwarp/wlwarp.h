#include <stdint.h>
#include <wayland-client.h>

struct wlwarp {
	struct wl_display *dpy;
	struct wl_event_queue *queue;
	struct wl_registry *reg;
	struct wl_seat *seat;
	struct wl_pointer *pointer;
	struct wp_pointer_warp_v1 *warp;
	struct wl_surface *focus;
	uint32_t enter_serial;
};

struct wlwarp *wlwarp_new(struct wl_display *dpy);
int wlwarp_available(struct wlwarp *w);
int wlwarp_warp(struct wlwarp *w, struct wl_surface *surf, int x, int y);
