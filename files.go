package main

import (
	"log"
	"os"
	"path/filepath"

	"github.com/pandyzhou/atelier/internal/features/crypt"
)

// cryptPage is the page that encrypts and decrypts files.
func (a *app) cryptPage() *crypt.Crypt {
	for _, f := range a.features {
		if c, ok := f.(*crypt.Crypt); ok {
			return c
		}
	}
	return nil
}

// openFiles shows the page that encrypts and decrypts files and does the
// files handed to the app, those relative to wd.
func (a *app) openFiles(files []string, wd string) {
	c := a.cryptPage()
	if c == nil {
		return
	}
	paths := make([]string, len(files))
	for i, f := range files {
		if !filepath.IsAbs(f) && wd != "" {
			f = filepath.Join(wd, f)
		}
		paths[i] = f
	}
	a.selected = c.ID()
	c.Open(paths)
}

// syncMenu keeps the entry of .age files' context menu pointing at this
// copy of the app, which moves with updates, unless it was turned off.
// Development builds, run from anywhere, leave the menu as it is.
func (a *app) syncMenu() {
	c := a.cryptPage()
	if c == nil || version() == "开发版" || !c.MenuWanted() {
		return
	}
	exe, err := os.Executable()
	if err != nil || crypt.MenuSet(exe) {
		return
	}
	if err := crypt.SetMenu(true, exe); err != nil {
		log.Printf("context menu: %v", err)
	}
}
