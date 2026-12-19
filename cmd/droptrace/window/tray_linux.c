//go:build linux && gui && cgo

// The tray icon of the Linux desktop app (Ayatana AppIndicator): see
// gui_linux.go. Only built with -tags gui (and cgo) on Linux; the window and
// dialogs are in gtk_linux.c.

#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>
#include <libayatana-appindicator/app-indicator.h>
#include "gui_linux.h"

static AppIndicator *dt_ind = NULL;
static GtkWidget *dt_items[16];
static GtkWidget *dt_prof_menu = NULL; // the Profiles submenu

// ---- the tray icon ----

static void dt_on_menu(GtkMenuItem *item, gpointer id) { goMenu(GPOINTER_TO_INT(id)); }

// Menu items, by id (matching the constants in Go).
static GtkWidget *dt_item(GtkWidget *menu, int id, const char *label) {
	GtkWidget *it = (label == NULL) ? gtk_separator_menu_item_new() : gtk_menu_item_new_with_label(label);
	if (label != NULL && id > 0) g_signal_connect(it, "activate", G_CALLBACK(dt_on_menu), GINT_TO_POINTER(id));
	gtk_menu_shell_append(GTK_MENU_SHELL(menu), it);
	if (id >= 0 && id < 16) dt_items[id] = it;
	return it;
}

void dt_tray(const char *icon) {
	dt_ind = app_indicator_new("droptrace", icon, APP_INDICATOR_CATEGORY_APPLICATION_STATUS);
	app_indicator_set_title(dt_ind, "DropTrace");
	GtkWidget *m = gtk_menu_new();
	gtk_widget_set_sensitive(dt_item(m, 1, "DropTrace"), FALSE); // the status line
	dt_item(m, -1, NULL);
	dt_item(m, 2, "Open dashboard");
	dt_item(m, 3, "Settings");
	dt_item(m, -1, NULL);
	dt_item(m, 4, "Save PDF report, last 24 hours...");
	dt_item(m, 5, "Save evidence ZIP, last 7 days...");
	dt_item(m, 6, "Open logs folder");
	dt_prof_menu = gtk_menu_new();
	gtk_menu_item_set_submenu(GTK_MENU_ITEM(dt_item(m, 14, "Profiles")), dt_prof_menu);
	dt_item(m, -1, NULL);
	gtk_widget_set_sensitive(dt_item(m, 7, "Service"), FALSE); // the service line
	dt_item(m, 8, "Start service (admin)");
	dt_item(m, 9, "Restart service (admin)");
	dt_item(m, 10, "Stop service (admin)");
	dt_item(m, -1, NULL);
	dt_item(m, 13, "Check for updates now");
	dt_item(m, 11, "Update available");
	dt_item(m, 12, "Quit (the service keeps running)");
	gtk_widget_show_all(m);
	app_indicator_set_menu(dt_ind, GTK_MENU(m));
	app_indicator_set_status(dt_ind, APP_INDICATOR_STATUS_ACTIVE);
}

void dt_set_tray(const char *icon, const char *tip) {
	if (dt_ind == NULL) return;
	app_indicator_set_icon_full(dt_ind, icon, tip);
	gtk_menu_item_set_label(GTK_MENU_ITEM(dt_items[1]), tip);
}

void dt_set_label(int id, const char *label) {
	if (id > 0 && id < 16 && dt_items[id] != NULL) gtk_menu_item_set_label(GTK_MENU_ITEM(dt_items[id]), label);
}
void dt_set_visible(int id, int on) {
	if (id > 0 && id < 16 && dt_items[id] != NULL) gtk_widget_set_visible(dt_items[id], on);
}

// The Profiles submenu is made again whenever the profiles change: emptied,
// then one radio item per profile (the monitored one ticked).
void dt_profiles_clear(void) {
	if (dt_prof_menu != NULL) gtk_container_foreach(GTK_CONTAINER(dt_prof_menu), (GtkCallback)gtk_widget_destroy, NULL);
}
void dt_profiles_add(int id, const char *label, int active) {
	if (dt_prof_menu == NULL) return;
	GtkWidget *it = gtk_check_menu_item_new_with_label(label);
	gtk_check_menu_item_set_draw_as_radio(GTK_CHECK_MENU_ITEM(it), TRUE);
	gtk_check_menu_item_set_active(GTK_CHECK_MENU_ITEM(it), active); // before the signal, so it doesn't fire
	g_signal_connect(it, "activate", G_CALLBACK(dt_on_menu), GINT_TO_POINTER(id));
	gtk_menu_shell_append(GTK_MENU_SHELL(dt_prof_menu), it);
	gtk_widget_show(it);
}

// Is there a tray to put the icon in? (Plain GNOME has none unless the
// AppIndicator extension is installed.)
int dt_has_tray(void) {
	GError *err = NULL;
	GDBusConnection *c = g_bus_get_sync(G_BUS_TYPE_SESSION, NULL, &err);
	if (c == NULL) {
		if (err) g_error_free(err);
		return 0;
	}
	gboolean has = FALSE;
	GVariant *r = g_dbus_connection_call_sync(c, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
		"NameHasOwner", g_variant_new("(s)", "org.kde.StatusNotifierWatcher"), G_VARIANT_TYPE("(b)"),
		G_DBUS_CALL_FLAGS_NONE, 1000, NULL, &err);
	if (r != NULL) {
		g_variant_get(r, "(b)", &has);
		g_variant_unref(r);
	}
	if (err) g_error_free(err);
	g_object_unref(c);
	return has ? 1 : 0;
}
