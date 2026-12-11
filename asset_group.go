package banexg

import (
	"strings"

	"github.com/banbox/banexg/errs"
)

// Groups are named sets of instruments whose members change over time: the constituents of an index, the
// members of an industry sector, the instruments carrying a status flag. A group id is "<kind>:<id>":
//
//	index:000300.SH          constituents of the index with that symbol of the source
//	sector:SW2021:801010.SI  members of a sector; the id is "<classification scheme>:<sector code>"
//	flag:risk_warning        instruments carrying a flag (GroupFlag*)
const (
	GroupIndex  = "index"
	GroupSector = "sector"
	GroupFlag   = "flag"

	// FlagRiskWarning marks instruments under an exchange risk warning (special treatment, e.g. ST in China).
	FlagRiskWarning = "risk_warning"
	// FlagSuspended marks instruments suspended from trading.
	FlagSuspended = "suspended"
)

// GroupID joins a kind and the parts of its id: GroupID(GroupSector, "SW2021", "801010.SI").
func GroupID(kind string, parts ...string) string {
	return kind + ":" + strings.Join(parts, ":")
}

// SplitGroupID splits a group id into its kind and id ("" kind when group has no "<kind>:" prefix).
func SplitGroupID(group string) (kind, id string) {
	kind, id, ok := strings.Cut(group, ":")
	if !ok {
		return "", group
	}
	return kind, id
}

// GroupInfo describes a group a source can list the members of.
type GroupInfo struct {
	Group  string `json:"group"`  // group id, see GroupID
	Name   string `json:"name"`   // display name of the source
	Parent string `json:"parent"` // group id of the parent sector, "" at the top level
	Level  int    `json:"level"`  // depth in a classification scheme (1 = top), 0 when not hierarchical
	Info   *Info  `json:"info"`
}

// GroupMember is one membership interval [Start, End) of a symbol in a group.
type GroupMember struct {
	Symbol string  `json:"symbol"`
	Start  int64   `json:"start"`  // unix ms the membership took effect; 0 = before the history of the source
	End    int64   `json:"end"`    // unix ms from which the symbol is no longer a member; 0 = still a member
	Weight float64 `json:"weight"` // weight in the group in decimal (0.05 = 5%); 0 when the source has none
}

// GroupSnapshot is the complete member list of a group at one point in time.
type GroupSnapshot struct {
	Time    int64          `json:"time"`    // unix ms the list is valid at (start of the day for daily sources)
	Members []*GroupMember `json:"members"` // Symbol and Weight only; Start and End are not set
}

// Constituents is the membership history of a group in the form the source publishes it. Exactly one of
// Intervals and Snapshots is used:
//
//   - Intervals: the source knows when each membership began and ended. The list holds every interval that
//     overlaps the requested range, ascending by Start then Symbol.
//   - Snapshots: the source only publishes complete member lists at points in time (e.g. monthly index
//     weights), ascending by Time. A change is only known to have happened between two snapshots: callers
//     that need intervals date a change at the later snapshot and must not assume anything about the time
//     before the first one.
type Constituents struct {
	Group     string           `json:"group"`
	Intervals []*GroupMember   `json:"intervals"`
	Snapshots []*GroupSnapshot `json:"snapshots"`
	// Snapshot is true when the source answers with Snapshots (also when it returned none for the range).
	Snapshot bool `json:"snapshot"`
}

// ConstituentFetcher is an optional capability of data sources that publish group membership: index
// constituents, industry classification, status flags. Which kinds and groups a source serves is listed in its
// readme; a group it does not serve is errs.CodeNotSupport.
type ConstituentFetcher interface {
	// FetchGroups lists the groups of a kind (GroupIndex, GroupSector, GroupFlag) the source serves.
	FetchGroups(kind string, params map[string]interface{}) ([]*GroupInfo, *errs.Error)
	// FetchConstituents returns the membership of a group between since and until (unix ms, both included;
	// until <= 0: up to now, since <= 0: from the start of the source's history).
	FetchConstituents(group string, since, until int64, params map[string]interface{}) (*Constituents, *errs.Error)
}
