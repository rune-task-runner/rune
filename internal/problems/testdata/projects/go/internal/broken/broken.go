// Package broken does not compile.
package broken

type Namer interface {
	Name() string
}

type thing struct{}

func (thing) name() string { return "thing" }

// New returns a Namer.
func New() Namer {
	return thing{}
}

// Count returns a count.
func Count() int {
	return undefinedCount
}
