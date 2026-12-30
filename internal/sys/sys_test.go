package sys

import "testing"

func TestExpandVars(t *testing.T) {
	env := map[string]string{"A": "x", "NVM_HOME": `C:\nvm`}
	look := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	for in, want := range map[string]string{
		`%nvm_home%;C:\b`: `C:\nvm;C:\b`,
		`100%`:            `100%`,
		`%no%%A%`:         `%no%x`,
		`%%`:              `%%`,
		`a%A%b%A%`:        `axbx`,
	} {
		if got := ExpandVars(in, look); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestUnder(t *testing.T) {
	if !Under("/a/B/c", "/a/b") || Under("/a/bc", "/a/b") || !Under("/a/b", "/A/b/") || Under("", "/a") {
		t.Fatal("Under is wrong")
	}
}
