// Package config reads runtime settings from environment variables.
//
// Every value that depends on the machine the viewer runs on (library location,
// database file, cache directory, credentials, listen address) comes from here, so
// nothing environment specific is hard-coded elsewhere.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ImageFormat is the encoding used for downscaled page images.
type ImageFormat string

const (
	FormatWebP ImageFormat = "webp"
	FormatAVIF ImageFormat = "avif"
)

// MediaType returns the Content-Type for the format.
func (f ImageFormat) MediaType() string {
	return "image/" + string(f)
}

// Settings holds every runtime setting.
type Settings struct {
	LibraryDir     string
	DBPath         string
	CacheDir       string
	StaticDir      string
	ImageFormat    ImageFormat
	ImageQuality   int
	DisplayMaxEdge int
	ThumbMaxEdge   int
	APIToken       string
	CORSOrigins    []string
	ScanOnStartup  bool
	Listen         string
}

// AuthEnabled reports whether API requests must carry a bearer token.
func (s Settings) AuthEnabled() bool {
	return s.APIToken != ""
}

// defaultQuality is tuned per format: AVIF reaches the same visual quality at a lower
// number than WebP.
var defaultQuality = map[ImageFormat]int{FormatWebP: 75, FormatAVIF: 55}

// Load builds Settings from a lookup function such as os.LookupEnv.
func Load(lookup func(string) (string, bool)) (Settings, error) {
	get := func(name, def string) string {
		if v, ok := lookup(name); ok && v != "" {
			return v
		}
		return def
	}
	var errs []error
	intVar := func(name string, def, low, high int) int {
		raw := get(name, "")
		if raw == "" {
			return def
		}
		v, err := strconv.Atoi(raw)
		if err != nil || v < low || v > high {
			errs = append(errs, fmt.Errorf("%s must be an integer between %d and %d", name, low, high))
			return def
		}
		return v
	}

	s := Settings{
		LibraryDir: get("MMV_LIBRARY_DIR", "/data/comics"),
		DBPath:     get("MMV_DB_PATH", "/var/lib/media-mix-viewer/library.db"),
		CacheDir:   get("MMV_CACHE_DIR", "/var/cache/media-mix-viewer"),
		StaticDir:  get("MMV_STATIC_DIR", ""),
		Listen:     get("MMV_LISTEN", ":8080"),
	}

	s.ImageFormat = ImageFormat(strings.ToLower(get("MMV_IMAGE_FORMAT", string(FormatWebP))))
	if _, ok := defaultQuality[s.ImageFormat]; !ok {
		errs = append(errs, errors.New("MMV_IMAGE_FORMAT must be webp or avif"))
		s.ImageFormat = FormatWebP
	}
	s.ImageQuality = intVar("MMV_IMAGE_QUALITY", defaultQuality[s.ImageFormat], 1, 100)
	s.DisplayMaxEdge = intVar("MMV_DISPLAY_MAX_EDGE", 2048, 256, 8192)
	s.ThumbMaxEdge = intVar("MMV_THUMB_MAX_EDGE", 360, 64, 1024)

	s.APIToken = get("MMV_API_TOKEN", "")
	if s.APIToken != "" && len(s.APIToken) < 16 {
		errs = append(errs, errors.New("MMV_API_TOKEN must be at least 16 characters"))
	}
	for _, o := range strings.Split(get("MMV_CORS_ORIGINS", ""), ",") {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o == "" {
			continue
		}
		if o != "*" && !strings.HasPrefix(o, "http://") && !strings.HasPrefix(o, "https://") {
			errs = append(errs, fmt.Errorf("MMV_CORS_ORIGINS entry %q must start with http:// or https://", o))
			continue
		}
		s.CORSOrigins = append(s.CORSOrigins, o)
	}

	switch strings.ToLower(get("MMV_SCAN_ON_STARTUP", "true")) {
	case "1", "true", "yes", "on":
		s.ScanOnStartup = true
	case "0", "false", "no", "off":
		s.ScanOnStartup = false
	default:
		errs = append(errs, errors.New("MMV_SCAN_ON_STARTUP must be true or false"))
	}
	return s, errors.Join(errs...)
}

// FromEnv loads Settings from the process environment.
func FromEnv() (Settings, error) {
	return Load(os.LookupEnv)
}
