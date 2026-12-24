package banexgtest

import (
	"os"

	"github.com/banbox/banexg"
)

// Offline tests must not reach a venue: importing this package stops exchanges from reading the venue clock unless
// they ask for it (OptTimeSync true) or live tests are on.
func init() {
	if os.Getenv("BANEXG_LIVE") != "1" {
		banexg.DefaultTimeSync = false
	}
}
