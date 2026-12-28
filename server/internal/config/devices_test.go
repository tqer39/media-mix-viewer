package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/devices"
)

func TestDevicesDir(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	for _, d := range []string{"lib", "state", "cache", "devices"} {
		if err := os.Mkdir(at(d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	load := func(change map[string]string) (Settings, error) {
		env := map[string]string{"MMV_LIBRARY_DIR": at("lib"), "MMV_DB_PATH": at("state/library.db"), "MMV_CACHE_DIR": at("cache"),
			"MMV_API_TOKEN": "view-dummy-0123456789", "MMV_ADMIN_TOKEN": "admin-dummy-0123456789", "MMV_DEVICES_DIR": at("devices")}
		for k, v := range change {
			env[k] = v
		}
		return Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	}
	ours := devices.Prefix + "dummy-0123456789"
	for name, change := range map[string]map[string]string{"as documented": nil, "not there yet": {"MMV_DEVICES_DIR": at("later")}} {
		if s, err := load(change); err != nil || s.DevicesDir == "" {
			t.Fatal(name, err)
		}
	}
	for name, change := range map[string]map[string]string{
		"no viewing token":              {"MMV_API_TOKEN": ""},
		"no administrator token":        {"MMV_ADMIN_TOKEN": ""},
		"no token":                      {"MMV_API_TOKEN": "", "MMV_ADMIN_TOKEN": ""},
		"viewing token looks like ours": {"MMV_API_TOKEN": ours},
		"admin token looks like ours":   {"MMV_ADMIN_TOKEN": ours},
		"relative":                      {"MMV_DEVICES_DIR": "devices"},
		"beside the database":           {"MMV_DEVICES_DIR": at("state")},
		"below the database":            {"MMV_DEVICES_DIR": at("state/devices")},
		"above the database":            {"MMV_DEVICES_DIR": base},
		"in the library":                {"MMV_DEVICES_DIR": at("lib/devices")},
		"in the cache":                  {"MMV_DEVICES_DIR": at("cache")},
	} {
		if s, err := load(change); err == nil {
			t.Errorf("%s: accepted %q", name, s.DevicesDir)
		}
	}
	if err := os.Symlink(at("state"), at("link")); err == nil {
		if _, err := load(map[string]string{"MMV_DEVICES_DIR": at("link")}); err == nil {
			t.Error("a link to the database's folder")
		}
	}
	// Without the setting such tokens stay as good as any other.
	if _, err := load(map[string]string{"MMV_DEVICES_DIR": "", "MMV_API_TOKEN": ours}); err != nil {
		t.Fatal(err)
	}
}
