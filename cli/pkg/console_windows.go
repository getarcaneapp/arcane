//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// Legacy Windows consoles print ANSI escapes literally until VT processing is on.
func init() {
	for _, file := range []*os.File{os.Stdout, os.Stderr} {
		var mode uint32
		handle := windows.Handle(file.Fd())
		if windows.GetConsoleMode(handle, &mode) == nil {
			_ = windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
		}
	}
}
