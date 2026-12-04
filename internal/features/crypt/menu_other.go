//go:build !windows

package crypt

import "errors"

// MenuCommand is the command line the entry runs: the app, given the file.
func MenuCommand(exe string) string { return `"` + exe + `" ` + Flag + ` "%1"` }

// SetMenu has no context menu to change outside Windows.
func SetMenu(on bool, exe string) error {
	if on {
		return errors.New("只有 Windows 有资源管理器右键菜单")
	}
	return nil
}

// MenuSet is false outside Windows.
func MenuSet(exe string) bool { return false }
