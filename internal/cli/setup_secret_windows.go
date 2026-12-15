//go:build windows

package cli

import (
	"io"
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32       = syscall.NewLazyDLL("kernel32.dll")
	getConsoleMode = kernel32.NewProc("GetConsoleMode")
	setConsoleMode = kernel32.NewProc("SetConsoleMode")
)

const enableEchoInput = 0x0004

// readSecret reads one line with the console echo turned off, so a pasted key
// never appears on the screen. A pipe has no echo to turn off.
func readSecret(in io.Reader) (string, error) {
	h := syscall.Handle(os.Stdin.Fd())
	var mode uint32
	if r, _, _ := getConsoleMode.Call(uintptr(h), uintptr(unsafe.Pointer(&mode))); r == 0 {
		return readLine(in)
	}
	setConsoleMode.Call(uintptr(h), uintptr(mode&^enableEchoInput))
	defer setConsoleMode.Call(uintptr(h), uintptr(mode))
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
