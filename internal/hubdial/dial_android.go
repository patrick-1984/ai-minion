//go:build android

package hubdial

import (
	"net/http"
	"os"
	"sync"
)

var active = sync.OnceValues(func() (*Override, error) { return Parse(os.Getenv(EnvName)) })

// Dial wraps next with the override from [EnvName]. Without one it returns
// next unchanged; with an invalid one every dial fails with the reason.
func Dial(next DialFunc) DialFunc {
	o, err := active()
	return dialWith(o, err, next)
}

// The default transport (cloned by the OTLP exporters, used by any plain
// http.Get) follows the override as well.
func init() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		if o, err := active(); err == nil && o != nil {
			t.DialContext = o.Wrap(t.DialContext)
		}
	}
}

// NetworkChanged tells the active override that the device's network
// changed: the next dial tries normal name resolution first (AND-31).
func NetworkChanged() {
	if o, err := active(); err == nil && o != nil {
		o.NetworkChanged()
	}
}

// IdentityMismatch tells the active override that the Hub reached did not
// prove the pinned identity: a fallback in use ends.
func IdentityMismatch() {
	if o, err := active(); err == nil && o != nil {
		o.IdentityMismatch()
	}
}

// CurrentStatus is the state of the active override; nil without one.
func CurrentStatus() *Status {
	o, err := active()
	if err != nil {
		return &Status{Active: true, LastResolutionError: err.Error()}
	}
	if o == nil {
		return nil
	}
	st := o.Status()
	return &st
}
