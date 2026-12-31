//go:build darwin && !cgo

package shell

import "errors"

// Without Apple's compiler these parts are missing. Such a build is only good
// for checking the code on another system.
var errPlain = errors.New("this build cannot do that")

func trashItem(string) error                { return errPlain }
func Icon(string, int, int) ([]byte, error) { return nil, errPlain }
func DarkMode() bool                        { return false }
func Appearance(string)                     {}
func OnQuit(func() bool)                    {}
func TitleBar() int                         { return 28 }
