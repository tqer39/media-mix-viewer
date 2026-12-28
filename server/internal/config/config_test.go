package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
}

func TestDefaults(t *testing.T) {
	s, err := Load(lookup(nil))
	if err != nil {
		t.Fatal(err)
	}
	if s.LibraryDir != "/data/comics" || s.ImageFormat != FormatWebP || s.ImageQuality != 75 {
		t.Fatalf("unexpected defaults: %+v", s)
	}
	if s.AuthEnabled() || !s.ScanOnStartup || s.Listen != ":8080" {
		t.Fatalf("unexpected defaults: %+v", s)
	}
}

func TestAVIFDefaultQuality(t *testing.T) {
	s, err := Load(lookup(map[string]string{"MMV_IMAGE_FORMAT": "AVIF"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.ImageFormat != FormatAVIF || s.ImageQuality != 55 || s.ImageFormat.MediaType() != "image/avif" {
		t.Fatalf("got %+v", s)
	}
}

func TestInvalidValues(t *testing.T) {
	cases := []map[string]string{
		{"MMV_IMAGE_FORMAT": "png"},
		{"MMV_ADMIN_TOKEN": "short"},
		{"MMV_ADMIN_TOKEN": "same-test-0123456789", "MMV_API_TOKEN": "same-test-0123456789"},
		{"MMV_MOUNTS": "invalid"},
		{"MMV_IMAGE_QUALITY": "0"},
		{"MMV_DISPLAY_MAX_EDGE": "abc"},
		{"MMV_API_TOKEN": "short"},
		{"MMV_CORS_ORIGINS": "example.test"},
		{"MMV_SCAN_ON_STARTUP": "maybe"},
	}
	for _, env := range cases {
		if _, err := Load(lookup(env)); err == nil {
			t.Errorf("expected error for %v", env)
		}
	}
}

func TestAuthAndCORS(t *testing.T) {
	s, err := Load(lookup(map[string]string{
		"MMV_API_TOKEN":    "0123456789abcdef",
		"MMV_CORS_ORIGINS": " https://a.example.test/ , http://localhost:5173,,",
	}))
	if err != nil || !s.AuthEnabled() {
		t.Fatalf("auth not enabled: %v %+v", err, s)
	}
	if len(s.CORSOrigins) != 2 || s.CORSOrigins[0] != "https://a.example.test" {
		t.Fatalf("cors: %v", s.CORSOrigins)
	}
}

func TestMountConfig(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	valid := Mount{ID: "archive", Name: "Archive", Path: other}
	for _, tc := range []struct {
		mounts []Mount
		ok     bool
	}{
		{[]Mount{{Writable: true, ID: "books", Name: "Books", Path: other}}, false},
		{[]Mount{valid}, true}, {[]Mount{valid, valid}, false},
		{[]Mount{{false, false, "", "library", "Main", other}}, false}, {[]Mount{{false, false, "", "../escape", "Other", other}}, false},
		{[]Mount{{false, false, "", "other", "Other", "../relative"}}, false}, {[]Mount{{false, false, "", "other", "Other", filepath.Join(root, "sub")}}, false},
	} {
		raw, _ := json.Marshal(tc.mounts)
		_, err := Load(lookup(map[string]string{"MMV_LIBRARY_DIR": root, "MMV_MOUNTS": string(raw), "MMV_ADMIN_TOKEN": "admin-test-0123456789"}))
		if (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}

func TestMountAlias(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skip(err)
	}
	for _, p := range []string{alias, filepath.Join(alias, "missing", "child")} {
		raw, _ := json.Marshal([]Mount{{ID: "extra", Name: "Extra", Path: p}})
		if _, err := Load(lookup(map[string]string{"MMV_LIBRARY_DIR": root, "MMV_MOUNTS": string(raw), "MMV_ADMIN_TOKEN": "admin-test-0123456789"})); err == nil {
			t.Fatal("accepted alias")
		}
	}
}

func TestDanglingMountAlias(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(filepath.Join(root, "missing"), alias); err != nil {
		t.Skip(err)
	}
	if _, err := resolveMount(filepath.Join(alias, "child")); err == nil {
		t.Fatal("accepted dangling alias")
	}
}

func TestWritableMangaOnly(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	for _, kind := range []string{"", "manga", "audio", "video"} {
		raw, err := json.Marshal([]Mount{{Kind: kind, Writable: true, ID: "other", Name: "Other", Path: other}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = Load(lookup(map[string]string{"MMV_LIBRARY_DIR": root, "MMV_MOUNTS": string(raw), "MMV_API_TOKEN": "viewer-test-0123456789", "MMV_ADMIN_TOKEN": "admin-test-0123456789"}))
		if (err == nil) != (kind == "" || kind == "manga") {
			t.Fatal(kind, err)
		}
	}
}

func TestFolderLayout(t *testing.T) {
	for raw, want := range map[string]string{"": "", "author/title": "author/title"} {
		s, err := Load(lookup(map[string]string{"MMV_FOLDER_LAYOUT": raw}))
		if err != nil || s.FolderLayouts.String() != want {
			t.Fatalf("%q: %v %v", raw, s.FolderLayouts, err)
		}
	}
	if s, _ := Load(lookup(nil)); s.FolderLayouts.String() != "" { // parent folders are private unless published
		t.Fatal(s.FolderLayouts)
	}
	if _, err := Load(lookup(map[string]string{"MMV_FOLDER_LAYOUT": "title/author"})); err == nil {
		t.Fatal("invalid layout accepted")
	}
}

func TestMoverSocket(t *testing.T) {
	if s, err := Load(lookup(nil)); err != nil || s.MoverSocket != "" {
		t.Fatal(s.MoverSocket, err)
	}
	path := filepath.Join(t.TempDir(), "mover.sock")
	if s, err := Load(lookup(map[string]string{"MMV_MOVER_SOCKET": path})); err != nil || s.MoverSocket != path {
		t.Fatal(s.MoverSocket, err)
	}
	if _, err := Load(lookup(map[string]string{"MMV_MOVER_SOCKET": "mover.sock"})); err == nil {
		t.Fatal("took a relative path")
	}
}

func TestPublicURL(t *testing.T) {
	for raw, want := range map[string]string{
		"": "", "https://viewer.example.com": "https://viewer.example.com", " https://Viewer.Example.com/ ": "https://viewer.example.com",
		"https://viewer.example.com:443": "https://viewer.example.com", "https://viewer.example.com:8443": "https://viewer.example.com:8443",
		"https://viewer": "https://viewer", "https://xn--eckwd4c7c.example": "https://xn--eckwd4c7c.example",
	} {
		s, err := Load(lookup(map[string]string{"MMV_PUBLIC_URL": raw}))
		if err != nil || s.PublicURL != want {
			t.Errorf("%q: %q %v", raw, s.PublicURL, err)
		}
	}
	for _, raw := range []string{
		"viewer.example.com", "http://viewer.example.com", "//viewer.example.com", "https://", "https:viewer.example.com",
		"https://viewer.example.com/app", "https://viewer.example.com//", "https://viewer.example.com?", "https://viewer.example.com/?a=1", "https://viewer.example.com#", "https://viewer.example.com/#/x",
		"https://user@viewer.example.com", "https://user:secret@viewer.example.com", "https://viewer.example.com:", "https://viewer.example.com:0", "https://viewer.example.com:99999", "https://viewer.example.com:x",
		"https://192.0.2.10", "https://[2001:db8::1]", "https://127.1", "https://viewer.0x7f", "https://localhost", "https://a.localhost:8443",
		"https://viewer.example.com.", "https://-viewer.example.com", "https://view_er.example.com", "https://例.example", "https://viewer.example.com,https://b.example.com", "https://viewer example.com",
	} {
		_, err := Load(lookup(map[string]string{"MMV_PUBLIC_URL": raw}))
		if err == nil {
			t.Errorf("accepted %q", raw)
		} else if raw != "https://" && strings.Contains(err.Error(), raw) {
			t.Errorf("the message repeats the value: %v", err)
		}
	}
}
