//go:build !windows

package tray

// Actions holds the callbacks the tray menu will invoke.
type Actions struct {
	Connect    func()
	Disconnect func()
	Quit       func()
}

// Init is a no-op on non-Windows platforms.
func Init() {}

// Run is a no-op on non-Windows platforms. onReady is called immediately
// with no-op hide and show functions.
func Run(onReady func(hide, show func()), actions Actions) {
	onReady(func() {}, func() {})
}

// Supported returns false on non-Windows platforms.
func Supported() bool { return false }

// Quit is a no-op on non-Windows platforms.
func Quit() {}
