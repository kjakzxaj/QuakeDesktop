package collect

import (
	"testing"

	"quake-desktop/internal/quakeapi"
)

func TestRowUnderRoots_rejectsFalsePositive(t *testing.T) {
	roots := []string{"ztgame.com"}
	bad := quakeapi.Row{Hostname: "beacon.ztgame.com.video", IP: "1.1.1.1", Port: "443"}
	if RowUnderRoots(bad, roots) {
		t.Fatal("should reject substring host")
	}
	ok := quakeapi.Row{Hostname: "www.ztgame.com", IP: "1.1.1.1", Port: "443"}
	if !RowUnderRoots(ok, roots) {
		t.Fatal("should accept subdomain")
	}
}