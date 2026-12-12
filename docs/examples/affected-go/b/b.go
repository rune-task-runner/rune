// Package b imports a, so a change to a reaches it.
package b

import "example.com/affected/a"

// Shout is a's greeting, louder.
func Shout() string { return a.Greeting() + "!" }
