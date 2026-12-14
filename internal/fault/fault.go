// Package fault is how this tool reports a failure: one sentence that says what
// failed and on what, one action the person can take, and the full error kept
// for --verbose and the log file.
package fault

import (
	"os"
	"strings"
)

// Fault is one failure as a person reads it.
type Fault struct {
	// Sentence says what failed, on what, and why in the shortest true form.
	Sentence string
	// Action is the one thing the person can do next. Empty when nothing can
	// be done, and the sentence then says so.
	Action string
	// Detail is the full error. It is printed only when verbose is on, and it
	// is never dropped: a bug report needs it.
	Detail error
}

// Error is the one line the person sees.
func (f *Fault) Error() string {
	if f.Action == "" {
		return f.Sentence
	}
	return f.Sentence + " — " + f.Action
}

// Unwrap keeps errors.Is and errors.As working through a Fault.
func (f *Fault) Unwrap() error { return f.Detail }

// Wrap builds a Fault around a cause. A nil cause still gives a Fault, so a
// caller can report a failure it only knows by description.
func Wrap(cause error, sentence, action string) *Fault {
	return &Fault{Sentence: sentence, Action: action, Detail: cause}
}

// New is Wrap without a cause.
func New(sentence, action string) *Fault {
	return &Fault{Sentence: sentence, Action: action}
}

var verbose bool

// SetVerbose turns the full detail on. The CLI sets it from --verbose.
func SetVerbose(on bool) { verbose = on }

// Verbose reports whether the full detail should be shown: --verbose, or
// OMNIHARNESS_DEBUG=1 for a run that cannot pass a flag.
func Verbose() bool {
	if verbose {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("OMNIHARNESS_DEBUG"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}
