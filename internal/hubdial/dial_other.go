//go:build !android

package hubdial

// Dial returns next unchanged (nil stays nil): the override exists only in
// the Android build.
func Dial(next DialFunc) DialFunc { return next }

// NetworkChanged does nothing: there is no override outside Android.
func NetworkChanged() {}

// IdentityMismatch does nothing: there is no override outside Android.
func IdentityMismatch() {}

// CurrentStatus is nil: there is no override outside Android.
func CurrentStatus() *Status { return nil }
