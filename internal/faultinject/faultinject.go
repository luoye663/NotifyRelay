// Package faultinject provides explicit harness-only process crash points.
package faultinject

import (
	"os"
	"sync"
)

var once sync.Once
var harnessEnabled = os.Getenv("NOTIFYRELAY_HARNESS") == "1"
var configuredPoint = os.Getenv("NOTIFYRELAY_FAULT_POINT")
var signalFile = os.Getenv("NOTIFYRELAY_FAULT_SIGNAL_FILE")

func Point(name string) {
	if !harnessEnabled || configuredPoint != name {
		return
	}
	once.Do(func() {
		if signalFile != "" {
			_ = os.WriteFile(signalFile, []byte(name+"\n"), 0o600)
		}
		select {}
	})
}
