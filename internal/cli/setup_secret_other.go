//go:build !windows

package cli

import (
	"io"
	"os"
	"os/exec"
)

// readSecret reads one line with the terminal echo turned off. A pipe has no
// echo to turn off.
func readSecret(in io.Reader) (string, error) {
	if f, ok := in.(*os.File); ok && isTerminal(f) {
		_ = exec.Command("stty", "-echo").Run()
		defer func() { _ = exec.Command("stty", "echo").Run() }()
	}
	return readLine(in)
}

// readLine reads until a newline, without echoing anything itself.
func readLine(in io.Reader) (string, error) {
	var b []byte
	one := make([]byte, 1)
	for {
		n, err := in.Read(one)
		if n > 0 {
			if one[0] == '\n' {
				break
			}
			if one[0] != '\r' {
				b = append(b, one[0])
			}
		}
		if err != nil {
			// End of input with nothing typed is an empty answer, not a fault:
			// the caller decides what an empty key means.
			break
		}
	}
	return string(b), nil
}
