package app

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"ximium/internal/catalog"
	"ximium/internal/scan"
)

// Login is an account that Ximium made up for a service.
type Login struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

func (a *App) passwords() map[string]string {
	all := map[string]string{}
	if b, err := os.ReadFile(a.file("logins.json")); err == nil {
		_ = json.Unmarshal(b, &all)
	}
	return all
}

// account gives a service that does not start without one a password that
// nobody can guess. It stays the same: the service takes it only once.
func (a *App) account(t *catalog.Tool, env map[string]string) error {
	l := t.Run.Login
	if l == nil {
		return nil
	}
	for _, k := range append([]string{l.Env}, l.Not...) {
		if a.Sys.Env(k) != "" {
			return nil
		}
	}
	all := a.passwords()
	if all[t.ID] == "" {
		all[t.ID] = strings.ToLower(rand.Text()[:16])
		b, _ := json.Marshal(all)
		if err := scan.WriteFile(a.file("logins.json"), b); err != nil {
			return fmt.Errorf("the password for %s could not be saved: %w", t.Name, err)
		}
	}
	env[l.Env] = all[t.ID]
	return nil
}

// login is what to sign in with, or nil when Ximium has nothing to do with it.
func (a *App) login(id string) (*Login, error) {
	it, err := a.find(id)
	if err != nil {
		return nil, err
	}
	t := catalog.Get(it.Tool)
	if t == nil || t.Run == nil || t.Run.Login == nil || it.Source == "container" {
		return nil, nil
	}
	if p := a.passwords()[t.ID]; p != "" {
		return &Login{t.Run.Login.User, p}, nil
	}
	return nil, nil
}
