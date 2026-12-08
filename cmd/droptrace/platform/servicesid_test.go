package platform

import (
	"testing"
)

func TestServiceSID(t *testing.T) {
	// Windows' own: NT SERVICE\TrustedInstaller.
	if got, want := ServiceSID("TrustedInstaller"), "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"; got != want {
		t.Fatalf("serviceSID(TrustedInstaller) = %s, want %s", got, want)
	}
	if ServiceSID("droptrace") != ServiceSID("DropTrace") {
		t.Fatal("a service SID ignores case")
	}
	// The scripts edition writes this one into its permissions as text
	// (scripts/engine/DropTrace.ps1, $SvcSid): keep them the same.
	if got := ServiceSID("droptrace"); got != droptraceServiceSID {
		t.Fatalf("serviceSID(droptrace) = %s; update droptraceServiceSID and the scripts' $SvcSid", got)
	}
}

func TestGUIDBytes(t *testing.T) {
	g := GuidBytes("00000000-0000-0000-c000-000000000046") // IUnknown
	if g != [16]byte{8: 0xc0, 15: 0x46} {
		t.Fatalf("IUnknown = % x", g)
	}
	g = GuidBytes("4e8a3389-c9d8-4bd2-b6b5-124fee6cc14d")
	if g[0] != 0x89 || g[3] != 0x4e || g[4] != 0xd8 || g[6] != 0xd2 || g[8] != 0xb6 || g[15] != 0x4d {
		t.Fatalf("layout = % x", g)
	}
}
