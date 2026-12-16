package transport

import "github.com/patrick-1984/ai-minion/internal/hubdial"

// The Worker reaches the Android Hub address override (internal/hubdial,
// AND-31) through the transport that dials with it: the Worker packages do
// not import internal/hub* directly (AD-1 import rule).

// HubDialStatus is the state of the Hub address override and its
// name-resolution fallback.
type HubDialStatus = hubdial.Status

// HubDialNetworkChanged tells the override that the device's network
// changed: the next dial tries normal name resolution first.
func HubDialNetworkChanged() { hubdial.NetworkChanged() }

// HubDialIdentityMismatch tells the override that the Hub reached did not
// prove the pinned identity: a fallback in use ends; none starts.
func HubDialIdentityMismatch() { hubdial.IdentityMismatch() }

// HubDialCurrent is the state of the override; nil without one.
func HubDialCurrent() *HubDialStatus { return hubdial.CurrentStatus() }
