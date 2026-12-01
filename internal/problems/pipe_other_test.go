//go:build !unix

package problems

import "errors"

func mkfifo(string) error { return errors.New("no named pipes") }
