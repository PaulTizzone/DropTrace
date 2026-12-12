//go:build !linux

package platform

// LogGroupMember: only Linux has a group that reads the logs.
func LogGroupMember() (listed, effective bool) { return false, false }
