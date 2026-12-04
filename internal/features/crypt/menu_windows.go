package crypt

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// menuKey is where the entry of .age files' context menu is, for the
// current user only: under HKEY_CURRENT_USER, which needs no administrator.
const (
	parentKey = `Software\Classes\SystemFileAssociations\.age`
	menuKey   = parentKey + `\shell\AtelierDecrypt`
)

// deleteIfEmpty deletes the key when it holds no keys and no values.
func deleteIfEmpty(path string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	info, err := k.Stat()
	k.Close()
	if err == nil && info.SubKeyCount == 0 && info.ValueCount == 0 {
		registry.DeleteKey(registry.CURRENT_USER, path)
	}
}

// MenuCommand is the command line the entry runs: the app, given the file.
func MenuCommand(exe string) string { return `"` + exe + `" ` + Flag + ` "%1"` }

// SetMenu puts the entry "用 Atelier 解密" in the context menu of .age files
// in Explorer, running exe, or takes it away.
func SetMenu(on bool, exe string) error {
	if !on {
		for _, k := range []string{menuKey + `\command`, menuKey} {
			if err := registry.DeleteKey(registry.CURRENT_USER, k); err != nil && !errors.Is(err, registry.ErrNotExist) {
				return err
			}
		}
		// The keys made on the way, when nothing else is in them now.
		for _, k := range []string{parentKey + `\shell`, parentKey} {
			deleteIfEmpty(k)
		}
		return nil
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, menuKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("MUIVerb", MenuLabel); err != nil {
		return err
	}
	if err := k.SetStringValue("Icon", `"`+exe+`",0`); err != nil {
		return err
	}
	cmd, _, err := registry.CreateKey(registry.CURRENT_USER, menuKey+`\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer cmd.Close()
	return cmd.SetStringValue("", MenuCommand(exe))
}

// MenuSet is whether the entry is there and runs exe.
func MenuSet(exe string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, menuKey+`\command`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("")
	return err == nil && v == MenuCommand(exe)
}
