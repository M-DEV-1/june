package ipc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"june/internal/agent"
	"june/internal/config"
	"june/internal/util"
	"path/filepath"
	"strings"
)

// TestSetupViewCarriesTheKeyRule checks GET /setup hands the window the same pattern the save route applies, so the window never holds a copy of the rule that can drift.
func TestSetupViewCarriesTheKeyRule(t *testing.T) {
	t.Setenv("JUNE_DATA_DIR", t.TempDir())
	// An empty home and PATH keep the brain rows from reading this machine's logins or running its programs.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	live := NewLiveConfig(&config.JuneConfig{}, nil, func(config.JuneConfig) error { return nil })
	handler := SetupRoutes(SetupDeps{Config: live, DataDir: t.TempDir()})["GET /setup"]

	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/setup", nil))
	var view SetupView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.KeyPattern != plausibleKey.String() {
		t.Errorf("key_pattern = %q, want %q", view.KeyPattern, plausibleKey.String())
	}
}

// A saved key is kept while its address stays, and is dropped when the address changes, so it is never sent to another server.
func TestModelServerKeyStaysWithItsAddress(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JUNE_DATA_DIR", dir)
	t.Setenv(config.ModelServerKeyVar, "")
	t.Cleanup(agent.ResetRouter)
	live := NewLiveConfig(&config.JuneConfig{}, nil, config.SaveConfig)
	handler := SetupRoutes(SetupDeps{Config: live, DataDir: dir})["POST /setup/model-server"]
	for _, step := range []struct{ body, address, key string }{
		{`{"address":"localhost:11434","model":"m","key":"k-1","save":true}`, "http://localhost:11434/v1", "k-1"},
		{`{"address":"http://localhost:11434/v1/","model":"n","save":true}`, "http://localhost:11434/v1", "k-1"},
		{`{"address":"https://example.com/api/v1","model":"n","save":true}`, "https://example.com/api/v1", ""},
	} {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodPost, "/setup/model-server", strings.NewReader(step.body)))
		vars, _ := util.ReadEnvFile(filepath.Join(dir, "env"))
		if got := agent.ConfiguredServer(); rec.Code != http.StatusOK || got.Address != step.address || got.Key != step.key || vars[config.ModelServerKeyVar] != step.key {
			t.Errorf("after %s: %d %+v, file %v", step.body, rec.Code, got, vars)
		}
	}
}
