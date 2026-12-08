package platform

import (
	"crypto/sha1" // #nosec G505 -- Windows defines service SIDs with SHA-1; not used for security here
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

// ServiceSID is the SID Windows gives a service ("NT SERVICE\name"):
// S-1-5-80 followed by the SHA-1 of the upper-cased name in UTF-16LE, as
// five little-endian numbers. It's worked out here rather than looked up,
// so permissions can name it before the service exists (and the scripts
// edition, which has no service, uses the same value).
func ServiceSID(name string) string {
	u := utf16.Encode([]rune(strings.ToUpper(name)))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	sum := sha1.Sum(b) // #nosec G401 -- see the import
	sid := "S-1-5-80"
	for i := 0; i < 5; i++ {
		sid += "-" + strconv.FormatUint(uint64(binary.LittleEndian.Uint32(sum[4*i:])), 10)
	}
	return sid
}

// droptraceServiceSID is serviceSID("droptrace"), written out for the docs
// and the scripts edition (servicesid_test.go keeps them the same).
const droptraceServiceSID = "S-1-5-80-3981340027-2730859088-609921469-1367576150-2363988371"

// GuidBytes is a GUID ("xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx") as Windows
// lays it out in memory: the first three parts little-endian, the rest as
// written. It panics on a malformed GUID (they're all constants).
func GuidBytes(s string) [16]byte {
	var g [16]byte
	h := strings.ReplaceAll(s, "-", "")
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 16 || len(s) != 36 {
		panic("bad GUID " + s)
	}
	binary.LittleEndian.PutUint32(g[0:], binary.BigEndian.Uint32(b[0:]))
	binary.LittleEndian.PutUint16(g[4:], binary.BigEndian.Uint16(b[4:]))
	binary.LittleEndian.PutUint16(g[6:], binary.BigEndian.Uint16(b[6:]))
	copy(g[8:], b[8:])
	return g
}

// LogGroupName is the Linux group that may read the logs (svcuser_linux.go).
const LogGroupName = about.Name + "-logs"
