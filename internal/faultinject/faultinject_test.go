package faultinject

import "testing"

func TestPointDisabledByDefault(t *testing.T) {
	Point("ingest")
}
