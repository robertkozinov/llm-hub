package sysmem

import "testing"

func TestTotalIsPlausible(t *testing.T) {
	if got := Total(); got < 512<<20 {
		t.Fatalf("Total() = %d bytes, less than any machine that runs the app", got)
	}
}
