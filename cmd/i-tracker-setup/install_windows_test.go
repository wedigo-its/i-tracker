//go:build windows

// install_windows_test.go
// The words of the box for every outcome of a run

package main

import (
	"testing"

	"i-tracker/internal/winsetup"
)

// Every step, failure and result has its words in the box (a missing one would be an empty line).
func TestEveryOutcomeHasAText(t *testing.T) {
	for s := winsetup.StepChecking; s <= winsetup.StepFinishing; s++ {
		if stepTexts[s] == "" {
			t.Errorf("step %d has no text", s)
		}
	}
	for k := winsetup.FailKept; k <= winsetup.FailBroken; k++ {
		if failTexts[k] == "" {
			t.Errorf("failure %d has no text", k)
		}
	}
	for r := winsetup.ResultInstalled; r <= winsetup.ResultNewerKept; r++ {
		if doneTexts[r] == "" {
			t.Errorf("result %v has no text", r)
		}
	}
}
