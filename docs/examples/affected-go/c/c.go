// Package c does not import b, but its tests do.
package c

// Name is the name c gives.
func Name() string { return "c" }
