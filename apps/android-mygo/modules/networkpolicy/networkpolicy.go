// Package networkpolicy contributes the Android cleartext manifest policy.
package networkpolicy

// Policy exposes the Android network security setting for diagnostics.
//
//mygo:native
type Policy interface {
	CleartextPermitted(host string) (bool, error)
}
