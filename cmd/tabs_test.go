package cmd

import (
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"june/internal/ipctoken"
	"june/internal/tabs"
)

func TestTabsRoute_NeedsTheExtensionsToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	route := tabsRoute(func(string) bool { return false }, func(tabs.News) {})
	ask := func(token string) int {
		r := httptest.NewRequest("POST", "/tabs", strings.NewReader(`{"site":"chat.test"}`))
		r.Header.Set(ipctoken.HeaderName, token)
		w := httptest.NewRecorder()
		route(w, r)
		return w.Code
	}
	if code := ask(""); code != 401 {
		t.Fatalf("before `june tabs` it answered %d", code)
	}
	dir, _ := tabs.Dir()
	_ = os.Mkdir(dir, 0755)
	_ = tabs.Install(dir)
	token, _ := ipctoken.Read(tabs.TokenPath(dir))
	// A second run keeps the token, and the folder is the owner's alone although it was there before.
	_ = tabs.Install(dir)
	if info, err := os.Stat(dir); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0700) {
		t.Errorf("the folder is %v, %v", info.Mode(), err)
	}
	if good, bad := ask(token), ask("wrong"); good != 204 || bad != 401 {
		t.Fatalf("the token answered %d and a wrong one %d", good, bad)
	}
}
