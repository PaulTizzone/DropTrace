// Package analyser works out what was measured: events and incidents from
// the rules, the baseline's limits, reports, the ISP report (PDF, CSV, text,
// ZIP), alerts, and the Viewer's reading of another computer's logs.
// Everything it says states what was measured, never a guessed cause.
//
// In v0.4.0-beta it comes to read only log records, live and from files
// (dev-docs/design/architecture.md); for now the engine still feeds its rules
// engine directly.
package analyser
