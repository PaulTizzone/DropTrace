// The GTK side of the Linux desktop app (gui_linux.c), as called from Go.
#ifndef DROPTRACE_GUI_LINUX_H
#define DROPTRACE_GUI_LINUX_H

// Go functions the C side calls (exported in gui_linux.go).
extern void goBridgeMessage(char *msg);
extern void goMenu(int id);
extern void goMainQueue(void);
extern void goWindowClosed(void);

void dt_wake(void);
void dt_show_window(const char *html, int width, int height, const char *icon);
void dt_run_js(const char *js);
int dt_window_visible(void);
void dt_tray(const char *icon);
void dt_set_tray(const char *icon, const char *tip);
void dt_set_label(int id, const char *label);
void dt_set_visible(int id, int on);
void dt_profiles_clear(void);
void dt_profiles_add(int id, const char *label, int active);
int dt_has_tray(void);
char *dt_file_dialog(int mode, const char *title, const char *suggested);
void dt_message(const char *text);
int dt_confirm(const char *text);
void dt_set_app_id(const char *id);

#endif
