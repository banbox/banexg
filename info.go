package banexg

import "github.com/banbox/banexg/utils"

// Info is the lazily parsed original payload of a normalized struct; see utils.Info.
type Info = utils.Info

// NewInfo wraps raw JSON as Info without copying it.
func NewInfo(raw []byte) *Info { return utils.NewInfo(raw) }

// InfoOf wraps a Go value (non-JSON protocols, payloads merged from several sources) as Info.
func InfoOf(v any) *Info { return utils.InfoOf(v) }
