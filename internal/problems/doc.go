// Package problems reads the output of a task that declares [problems] and
// turns it into structured problems for an agent's result (spec 063).
//
// An adapter reads what one tool prints: go, tsc, eslint, pytest or tofu, in
// the plain text or the native machine-readable format the task's author
// configured. Output is data: nothing it names is run, opened or followed,
// except a check that a Go test file exists inside the project.
//
// Everything is bounded: a line is read up to 64 KiB, a JSON or XML document
// up to 4 MiB, a run keeps 100 problems, and a message 4 KiB of the tool's
// text. Past a bound, the report says the list may be incomplete.
package problems
