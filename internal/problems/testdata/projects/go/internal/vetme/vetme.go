// Package vetme compiles and fails go vet.
package vetme

import "fmt"

// Show prints a number.
func Show() {
	fmt.Printf("%d\n", "not a number")
}
