// Package analyser works out what was measured: events and incidents from
// the rules, the baseline's limits, reports, the ISP report (PDF, CSV, text,
// ZIP), alerts, and the Viewer's reading of another computer's logs.
// Everything it says states what was measured, never a guessed cause.
//
// The Analyser (analyse.go) reads only the raw log, entry by entry, and
// gives the same results live and from files (dev-docs/design/architecture.md).
// Until step 3 of #31 is done, the engine still concludes for itself as well.
package analyser
