//go:build darwin && cgo

package shell

import "C"

var onQuit func() bool

// xQuitAsked is called on the thread of the window, which must not wait.
//
//export xQuitAsked
func xQuitAsked() {
	go func() { answerQuit(onQuit()) }()
}
