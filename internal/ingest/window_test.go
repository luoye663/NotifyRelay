package ingest

import "testing"

func TestFloorWindowHandlesNegativeMilliseconds(t *testing.T) {
	tests := map[int64]int64{-2001: -3000, -2000: -2000, -1999: -2000, -1: -1000, 0: 0, 999: 0, 1000: 1000}
	for value, want := range tests {
		if got := FloorWindow(value, 1000); got != want {
			t.Errorf("FloorWindow(%d)=%d want %d", value, got, want)
		}
	}
}
