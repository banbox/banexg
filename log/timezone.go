package log

import (
	"sync/atomic"
	"time"
)

var hostLocation = time.Local
var displayLocation atomic.Pointer[time.Location]

// DisplayLocation returns the configured display timezone or the host timezone.
func DisplayLocation() *time.Location {
	if location := displayLocation.Load(); location != nil {
		return location
	}
	return hostLocation
}

// SetDisplayLocation changes the process fallback for log and diagnostic output.
// A nil location restores the host timezone.
func SetDisplayLocation(location *time.Location) {
	displayLocation.Store(location)
}
