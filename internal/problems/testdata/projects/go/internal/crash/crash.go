// Package crash has a test that panics.
package crash

// Set stores v under k in m.
func Set(m map[string]int, k string, v int) { m[k] = v }
