// Package parse counts the words of a line.
package parse

import "strings"

// Words returns the number of words in s.
func Words(s string) int {
	return len(strings.Fields(s)) + 1
}
