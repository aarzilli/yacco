#ifndef NUCULAR_WLICON_H
#define NUCULAR_WLICON_H

#include <stdint.h>
#include <wayland-client.h>

struct xdg_toplevel;
struct xdg_toplevel_icon_manager_v1;

// nucular_wl_icon_init sets up the objects used by the other functions and
// adds a listener to mgr. shm and mgr must be bound on a private event queue
// of dpy, which must be dispatched to receive the preferred icon sizes.
void nucular_wl_icon_init(struct wl_display *dpy, struct wl_shm *shm,
                          struct xdg_toplevel_icon_manager_v1 *mgr);

// nucular_wl_icon_sizes writes the icon sizes preferred by the compositor to
// sizes, which must have room for max elements, and returns the number of
// sizes written (possibly 0).
int nucular_wl_icon_sizes(int32_t *sizes, int max);

// nucular_wl_icon_set sets the icon of toplevel to the size×size image in
// pixels, which must be in ARGB8888 format with premultiplied alpha.
// Returns 0 on success, -1 on failure.
int nucular_wl_icon_set(struct xdg_toplevel *toplevel,
                        struct wl_surface *surface, int32_t size,
                        const void *pixels);

#endif
