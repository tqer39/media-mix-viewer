// Package config reads runtime settings from environment variables.
//
// Every value that depends on the machine the viewer runs on (library location,
// database file, cache directory, credentials, listen address) comes from here, so
// nothing environment specific is hard-coded elsewhere.
package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/devices"
	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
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

// Mount is read-only unless explicitly configured for imports.
type Mount struct {
	PageEdit bool   `json:"pageEdit,omitempty"`
	Writable bool   `json:"writable"`
	Kind     string `json:"kind,omitempty"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
}

// CanImport restricts browser imports to explicitly writable manga roots.
func (m Mount) CanImport() bool {
	return m.Writable && (m.Kind == "" || m.Kind == "manga")
}

// Settings holds every runtime setting.
type Settings struct {
	PageTrash      string
	LibraryDir     string
	Mounts         []Mount
	AdminToken     string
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
	// PublicURL is the origin people open this server at by name, or empty.
	PublicURL string
	// DevicesDir holds the list of devices with tokens of their own, or is empty when
	// only the shared tokens are used.
	DevicesDir string
	// MoverSocket is where the mover listens, or empty if there is none.
	MoverSocket string
	// TrashBatch is how many books one operation may put in the trash.
	TrashBatch int
	// FolderLayouts gives folder levels a meaning for automatic metadata.
	FolderLayouts metadata.Layouts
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
		PageTrash:  get("MMV_PAGE_TRASH", ""),
		LibraryDir: get("MMV_LIBRARY_DIR", "/data/comics"),
		DBPath:     get("MMV_DB_PATH", "/var/lib/media-mix-viewer/library.db"),
		CacheDir:   get("MMV_CACHE_DIR", "/var/cache/media-mix-viewer"),
		StaticDir:  get("MMV_STATIC_DIR", ""),
		Listen:     get("MMV_LISTEN", ":8080"),

		MoverSocket: get("MMV_MOVER_SOCKET", ""),
	}
	if s.MoverSocket != "" && !filepath.IsAbs(s.MoverSocket) {
		errs = append(errs, errors.New("MMV_MOVER_SOCKET must be an absolute path"))
	}

	s.ImageFormat = ImageFormat(strings.ToLower(get("MMV_IMAGE_FORMAT", string(FormatWebP))))
	if _, ok := defaultQuality[s.ImageFormat]; !ok {
		errs = append(errs, errors.New("MMV_IMAGE_FORMAT must be webp or avif"))
		s.ImageFormat = FormatWebP
	}
	s.ImageQuality = intVar("MMV_IMAGE_QUALITY", defaultQuality[s.ImageFormat], 1, 100)
	s.DisplayMaxEdge = intVar("MMV_DISPLAY_MAX_EDGE", 2048, 256, 8192)
	s.ThumbMaxEdge = intVar("MMV_THUMB_MAX_EDGE", 360, 64, 1024)

	s.TrashBatch = intVar("MMV_TRASH_BATCH_LIMIT", 100, 1, 100)

	s.APIToken = get("MMV_API_TOKEN", "")
	if s.APIToken != "" && len(s.APIToken) < 16 {
		errs = append(errs, errors.New("MMV_API_TOKEN must be at least 16 characters"))
	}
	s.AdminToken = get("MMV_ADMIN_TOKEN", "")
	if s.AdminToken != "" && (len(s.AdminToken) < 16 || strings.TrimSpace(s.AdminToken) != s.AdminToken || strings.TrimSpace(s.APIToken) == s.AdminToken) {
		errs = append(errs, errors.New("MMV_ADMIN_TOKEN must be distinct, trimmed and at least 16 characters"))
	}
	if raw := get("MMV_MOUNTS", ""); raw != "" {
		if json.Unmarshal([]byte(raw), &s.Mounts) != nil || s.Mounts == nil {
			return Settings{}, errors.New("MMV_MOUNTS must be a JSON array")
		}
		if len(s.Mounts) > 0 && s.AdminToken == "" {
			return Settings{}, errors.New("MMV_MOUNTS requires MMV_ADMIN_TOKEN")
		}
		valid := regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")
		ids := map[string]bool{"library": true}
		first, err := filepath.Abs(s.LibraryDir)
		if err != nil {
			return Settings{}, err
		}
		paths := []string{first}
		for _, m := range s.Mounts {
			if m.PageEdit && (m.ID != "page-edit" || m.Writable || (m.Kind != "" && m.Kind != "manga") || s.APIToken == "" || s.PageTrash == "") {
				return Settings{}, errors.New("page editing requires the dedicated page-edit manga mount without imports, MMV_API_TOKEN and MMV_PAGE_TRASH")
			}
			if m.Writable && !m.CanImport() {
				return Settings{}, errors.New("only manga mounts can be writable")
			}
			if m.Writable && strings.TrimSpace(s.APIToken) == "" {
				return Settings{}, errors.New("writable mounts require MMV_API_TOKEN")
			}
			if (m.Kind != "" && m.Kind != "manga" && m.Kind != "audio" && m.Kind != "video") || !valid.MatchString(m.ID) || ids[m.ID] || strings.TrimSpace(m.Name) == "" || strings.ContainsAny(m.Name, "/\\") || !filepath.IsAbs(m.Path) || filepath.Clean(m.Path) != filepath.FromSlash(m.Path) {
				return Settings{}, errors.New("invalid or duplicate MMV_MOUNTS entry")
			}
			for _, other := range paths {
				if overlaps(other, m.Path) {
					return Settings{}, errors.New("mounts must not overlap")
				}
			}
			ids[m.ID] = true
			paths = append(paths, m.Path)
		}
	}
	if len(s.Mounts) > 0 {
		mounts := append([]Mount{{ID: "library", Path: s.LibraryDir}}, s.Mounts...)
		for _, err := range ValidateMounts(context.Background(), mounts) {
			if errors.Is(err, ErrOverlap) {
				return Settings{}, err
			}
		}
	}
	if s.PageTrash != "" {
		if !filepath.IsAbs(s.PageTrash) || filepath.Clean(s.PageTrash) != s.PageTrash {
			return Settings{}, errors.New("invalid MMV_PAGE_TRASH")
		}
		protected := []string{s.LibraryDir, s.StaticDir, s.CacheDir}
		for _, m := range s.Mounts {
			protected = append(protected, m.Path)
		}
		for _, p := range protected {
			if p == "" {
				continue
			}
			resolved, err := resolveMount(p)
			if err != nil || overlaps(resolved, s.PageTrash) {
				return Settings{}, errors.New("MMV_PAGE_TRASH must be private")
			}
		}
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

	if raw := strings.TrimSpace(get("MMV_PUBLIC_URL", "")); raw != "" {
		var ok bool
		if s.PublicURL, ok = publicOrigin(raw); !ok {
			// The value stays out of the log: it may name a private host.
			errs = append(errs, errors.New("MMV_PUBLIC_URL must be https:// and a host name (not an IP address or localhost), without a path"))
		}
	}

	if s.DevicesDir = get("MMV_DEVICES_DIR", ""); s.DevicesDir != "" {
		if err := s.checkDevices(); err != nil {
			return Settings{}, err
		}
	}

	layout := metadata.DefaultLayouts
	if v, ok := lookup("MMV_FOLDER_LAYOUT"); ok {
		layout = v // an empty value turns folder levels off
	}
	var err error
	if s.FolderLayouts, err = metadata.ParseLayouts(layout); err != nil {
		errs = append(errs, err)
		s.FolderLayouts, _ = metadata.ParseLayouts(metadata.DefaultLayouts)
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

// checkDevices refuses what would leave the server open, or tie the list of devices
// to the library's database: that folder goes back to an earlier state as a whole.
func (s Settings) checkDevices() error {
	if strings.TrimSpace(s.APIToken) == "" || s.AdminToken == "" {
		return errors.New("MMV_DEVICES_DIR requires MMV_API_TOKEN and MMV_ADMIN_TOKEN")
	}
	if strings.HasPrefix(strings.TrimSpace(s.APIToken), devices.Prefix) || strings.HasPrefix(s.AdminToken, devices.Prefix) {
		return fmt.Errorf("with MMV_DEVICES_DIR, MMV_API_TOKEN and MMV_ADMIN_TOKEN must not start with %s", devices.Prefix)
	}
	if !filepath.IsAbs(s.DevicesDir) || filepath.Clean(s.DevicesDir) != filepath.FromSlash(s.DevicesDir) {
		return errors.New("MMV_DEVICES_DIR must be an absolute path")
	}
	dir, err := resolveMount(s.DevicesDir)
	if err != nil {
		return errors.New("MMV_DEVICES_DIR cannot be looked up")
	}
	others := []string{s.LibraryDir, s.StaticDir, s.CacheDir, s.PageTrash, filepath.Dir(s.DBPath)}
	for _, m := range s.Mounts {
		others = append(others, m.Path)
	}
	for _, p := range others {
		if p == "" {
			continue
		}
		if p, err = filepath.Abs(p); err == nil {
			p, err = resolveMount(p)
		}
		if err != nil || overlaps(p, dir) {
			return errors.New("MMV_DEVICES_DIR must be a folder of its own, apart from the database, the cache and the library")
		}
	}
	return nil
}

var hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

// publicOrigin returns raw the way browsers write an origin, so that it can be
// compared with one. The last label starts with a letter: browsers read a number
// there, as in 127.1, as an IP address.
func publicOrigin(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Path != "" && u.Path != "/") || strings.ContainsAny(raw, "?#") {
		return "", false
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if len(host) > 253 || !hostName.MatchString(host) || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "", false
	}
	if port == "" {
		return "https://" + host, !strings.HasSuffix(u.Host, ":")
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", false
	}
	if n == 443 {
		return "https://" + host, true
	}
	return fmt.Sprintf("https://%s:%d", host, n), true
}

func overlaps(a, b string) bool {
	ab, e1 := filepath.Rel(a, b)
	ba, e2 := filepath.Rel(b, a)
	return (e1 == nil && filepath.IsLocal(ab)) || (e2 == nil && filepath.IsLocal(ba))
}

// Resolve even an offline mount's existing ancestors before checking nesting.
func resolveMount(p string) (string, error) {
	p = filepath.Clean(p)
	suffix := ""
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(resolved, suffix), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if info, statErr := os.Lstat(p); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", ErrOverlap
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, suffix), nil
		}
		suffix = filepath.Join(filepath.Base(p), suffix)
		p = parent
	}
}
