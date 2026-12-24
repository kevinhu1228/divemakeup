//go:build !unix

package platform

// IgnoreSIGPIPE is a no-op on non-Unix platforms.
func IgnoreSIGPIPE() {}
