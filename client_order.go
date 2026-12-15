package banexg

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"time"
)

// ClientOrderCapability exposes the adapter-owned client order ID contract.
// Different exchanges impose different character sets and layouts, so the
// caller must not construct these identifiers from an exchange name.
type ClientOrderCapability interface {
	BuildClientOrderID(namespace string, orderID int64, clientID string, randomize bool) string
}

// GetClientOrderCapability returns the optional adapter capability.
func GetClientOrderCapability(exchange interface{}) ClientOrderCapability {
	capability, ok := exchange.(ClientOrderCapability)
	if !ok || capability == nil {
		return nil
	}
	return capability
}

// BuildClientOrderID delegates formatting to an adapter. The boolean reports
// whether the adapter exposes the capability; an empty identifier is valid
// only as the result of an adapter that deliberately returned one.
func BuildClientOrderID(exchange interface{}, namespace string, orderID int64, clientID string, randomize bool) (string, bool) {
	capability := GetClientOrderCapability(exchange)
	if capability == nil {
		return "", false
	}
	return capability.BuildClientOrderID(namespace, orderID, clientID, randomize), true
}

// BuildHashedClientOrderID returns prefix + 6 char namespace hash + 12 digit order id + 4 digit random.
func BuildHashedClientOrderID(prefix, namespace string, orderID int64, randomize bool) string {
	randNum := 0
	if randomize {
		randNum = rand.Intn(10000)
	}
	return fmt.Sprintf("%s%s%012d%04d", prefix, hashClientOrderNamespace(namespace), orderID, randNum)
}

// ParseHashedClientOrderID returns the order id of a client id built by BuildHashedClientOrderID (0 when
// the namespace differs or the id is malformed).
func ParseHashedClientOrderID(botName, clientID string) int64 {
	if botName == "" || len(clientID) < 18 || !strings.HasPrefix(clientID, hashClientOrderNamespace(botName)) {
		return 0
	}
	id, err := strconv.ParseInt(clientID[6:18], 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func hashClientOrderNamespace(value string) string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	var hash uint64
	for _, char := range value {
		hash = hash*31 + uint64(char)
	}
	const size = 6
	result := make([]byte, size)
	for i := size - 1; i >= 0; i-- {
		result[i] = alphabet[hash%uint64(len(alphabet))]
		hash /= uint64(len(alphabet))
	}
	return string(result)
}

// ClientIDReuse says what a venue does when a create-order request repeats the client order id of an order it
// already knows. It is what a caller may assume after CodeExecutionUnknown: the request is never blindly resent,
// but a venue that rejects or answers idempotently makes a retry of the same id detectable, while a venue that
// creates a duplicate makes a resend unsafe whatever the id.
type ClientIDReuse string

const (
	// ClientIDReuseUnknown: not documented by the venue or not verified for the adapter; treat a resend as unsafe.
	ClientIDReuseUnknown ClientIDReuse = ""
	// ClientIDReuseRejected: the venue rejects the repeated id (CodeDuplicateRequest) and creates no second order.
	ClientIDReuseRejected ClientIDReuse = "rejected"
	// ClientIDReuseIdempotent: the venue answers with the original order and creates no second order.
	ClientIDReuseIdempotent ClientIDReuse = "idempotent"
	// ClientIDReuseDuplicate: the venue accepts the repeated id and creates a second order.
	ClientIDReuseDuplicate ClientIDReuse = "duplicate"
	// ClientIDReuseNone: the venue (or the adapter) has no client order id; the order can only be found by its
	// venue order id, so an unknown outcome cannot be reconciled by id.
	ClientIDReuseNone ClientIDReuse = "none"
)

// ClientIDScope says for how long a venue remembers a client order id, i.e. over which orders a repeat is detected.
type ClientIDScope string

const (
	// ClientIDScopeUnknown: the lifetime of the uniqueness check is not documented.
	ClientIDScopeUnknown ClientIDScope = ""
	// ClientIDScopeForever: an id is never reusable, whatever the state of the order that used it.
	ClientIDScopeForever ClientIDScope = "forever"
	// ClientIDScopeOpen: only open (resting, not yet filled or cancelled) orders are checked; once the first order
	// is closed the same id is accepted again and a resend creates a second order.
	ClientIDScopeOpen ClientIDScope = "open"
	// ClientIDScopeWindow: ids are remembered for ClientOrderTraits.Window after use (or until the order closes,
	// whichever the venue's rule states in Note).
	ClientIDScopeWindow ClientIDScope = "window"
)

// ClientIDEvidence is how well ClientOrderTraits.Reuse is established. The traits drive the decision whether a
// resend after CodeExecutionUnknown is safe, so only `documented` may be relied on.
type ClientIDEvidence string

const (
	// ClientIDEvidenceDocumented: an official page states the rule; ClientOrderTraits.Source holds its URL.
	ClientIDEvidenceDocumented ClientIDEvidence = "documented"
	// ClientIDEvidenceInferred: an official error code/message implies the rule but no page states it (or states
	// its scope); Source holds the error table.
	ClientIDEvidenceInferred ClientIDEvidence = "inferred"
	// ClientIDEvidenceUnknown: nothing reliable was found; Reuse is ClientIDReuseUnknown.
	ClientIDEvidenceUnknown ClientIDEvidence = "unknown"
)

// ClientOrderTraits are the static facts about client order ids that reconciliation after CodeExecutionUnknown
// depends on. A venue that rejects a repeated id reports it as errs.CodeDuplicateRequest in every adapter.
type ClientOrderTraits struct {
	// Reuse is the venue's answer to a repeated client order id.
	Reuse ClientIDReuse
	// Scope is how long the venue remembers an id (see ClientIDScope); Window is the duration for ClientIDScopeWindow.
	Scope  ClientIDScope
	Window time.Duration
	// Evidence is the evidence level of Reuse/Scope; Source is the official URL (or error table) and Retrieved the
	// date (YYYY-MM-DD) it was read. Both are empty only for ClientIDEvidenceUnknown, and for ClientIDReuseNone
	// when the adapter itself has no client id.
	Evidence  ClientIDEvidence
	Source    string
	Retrieved string
	// MaxLen is the maximum length of an id in characters (0: not documented); Charset describes the allowed
	// characters or format ("" : not documented).
	MaxLen  int
	Charset string
	// Note holds the caveats that do not fit the fields (market-specific differences, conflicting official pages).
	Note string
	// Lookup is what FetchOrder finds when it is given only ParamClientOrderId (see ClientLookup); LookupWindow is the
	// shortest documented retention of closed orders that carry fills under ClientLookupAny: a positive duration, 0
	// when the documentation states no retention (NOT "kept forever"), or LookupWindowUnlimited when the documentation
	// explicitly says such orders are kept without limit.
	// LookupEvidence, LookupSource and LookupRetrieved are the evidence level, official URL and read date (YYYY-MM-DD)
	// of Lookup/LookupWindow, with the same rules as Evidence/Source/Retrieved; LookupNote holds the market-specific
	// caveats (including earlier purging of closed orders without fills). A venue whose markets differ carries the
	// weakest value of its markets.
	Lookup          ClientLookup
	LookupWindow    time.Duration
	LookupEvidence  ClientIDEvidence
	LookupSource    string
	LookupRetrieved string
	LookupNote      string
}

// ClientLookup says what a lookup of one order by client order id (FetchOrder with ParamClientOrderId and no venue id)
// finds. It separates "the venue says it cannot" from "nobody established it", which a plain bool cannot.
type ClientLookup string

const (
	// ClientLookupUnknown: not established. The adapter does not look orders up by client id, or the official
	// documentation does not show it; nothing may be concluded. LookupNote says whether the adapter or the
	// documentation is the gap. LookupEvidence is unknown.
	ClientLookupUnknown ClientLookup = ""
	// ClientLookupNone: the venue's official API has no query of one order by client id (documented absence).
	ClientLookupNone ClientLookup = "none"
	// ClientLookupOpen: the lookup finds open orders; the documentation says it excludes closed orders, or the
	// adapter only searches open orders and a bounded part of the history. "Not found" does not prove that no order
	// was ever created: it may have been filled or cancelled.
	ClientLookupOpen ClientLookup = "open"
	// ClientLookupUnspecified: the lookup exists and works, but which order states it returns is not documented (or
	// the pages contradict each other). "Not found" proves nothing about closed orders.
	ClientLookupUnspecified ClientLookup = "unspecified"
	// ClientLookupAny: the lookup finds orders in every state (filled, cancelled, expired, rejected), within
	// ClientOrderTraits.LookupWindow when that is set.
	ClientLookupAny ClientLookup = "any"
)

// LookupWindowUnlimited is the LookupWindow of a venue whose official documentation explicitly states that closed
// orders are queryable without a time limit. A LookupWindow of 0 only means that no retention is stated.
const LookupWindowUnlimited time.Duration = -1

// CanLookupByClientID reports that FetchOrder can find an order by ParamClientOrderId alone (open orders at least).
func (t ClientOrderTraits) CanLookupByClientID() bool {
	return t.Lookup == ClientLookupOpen || t.Lookup == ClientLookupUnspecified || t.Lookup == ClientLookupAny
}

// NotFoundProvesAbsent reports whether an order-not-found answer of FetchOrder by client id, for an order created
// age ago, proves that the venue holds no live or executed order with that id: the lookup is documented to cover
// every state AND the retention is documented (a positive LookupWindow with age within it, or LookupWindowUnlimited).
// A venue that states no retention (LookupWindow 0) never qualifies. Closed orders that never had a fill may be
// purged earlier (LookupNote); they carry no exposure, so a same-id resend cannot duplicate one. Anything weaker
// (open-only, unspecified, inferred, unknown, retention not stated, or older than the window) leaves a filled
// original possible, so a same-id resend may then create a second order wherever ResendDetectable is false.
func (t ClientOrderTraits) NotFoundProvesAbsent(age time.Duration) bool {
	if t.Lookup != ClientLookupAny || t.LookupEvidence != ClientIDEvidenceDocumented {
		return false
	}
	return t.LookupWindow == LookupWindowUnlimited || t.LookupWindow > 0 && age <= t.LookupWindow
}

// ResendDetectable reports whether the venue is documented to refuse (or answer idempotently) a second create
// with the same client id for as long as the first order could still be unreconciled: Reuse rejected or idempotent,
// documented evidence, and an uniqueness scope that is not limited to open orders. When false, a resend with the
// same id must be treated as able to create a second order; only reconcile by lookup and, if the order is
// confirmed absent, retry with a NEW client order id.
func (t ClientOrderTraits) ResendDetectable() bool {
	if t.Evidence != ClientIDEvidenceDocumented {
		return false
	}
	if t.Reuse != ClientIDReuseRejected && t.Reuse != ClientIDReuseIdempotent {
		return false
	}
	return t.Scope == ClientIDScopeForever || t.Scope == ClientIDScopeWindow
}

// ClientOrderTraitsCapability is the optional capability of adapters that declare ClientOrderTraits. It is a
// property of the venue, not of an account, so it must not dereference the receiver (it is checked on a typed nil
// pointer by bex.ClientOrderTraitsOf).
type ClientOrderTraitsCapability interface {
	ClientOrderTraits() ClientOrderTraits
}
