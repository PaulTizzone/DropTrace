//go:build !web

package main

// Builds without -tags web (the CLI and the desktop apps) have no web server:
// WEB_PORT, WEB_BIND and METRICS are still valid settings, just not used.

const hasWebServer = false

func startWebServer(cfg *Config, r *runner) (func(), error) { return nil, nil }

func webPageLine(cfg *Config) string { return "" }
