package config

import (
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
