package ai

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Cache stores explanations so moving between files never re-runs the LLM
// for subjects already explained. It is a thin in-memory front-cache over
// an on-disk store (best-effort: I/O errors never fail a request).
type Cache struct {
	dir string // disk cache directory; "" disables disk persistence
	mu  sync.Mutex
	mem map[string]string
}

// NewCache creates a cache persisting to dir (created on first write).
// An empty dir keeps an in-memory-only cache.
func NewCache(dir string) *Cache {
	return &Cache{dir: dir, mem: make(map[string]string)}
}

// Dir returns the on-disk cache directory, or "" when memory-only.
func (c *Cache) Dir() string {
	return c.dir
}

// CacheKey hashes its parts into a stable filename-safe key. Parts are
// joined with NUL bytes so different part splits never collide.
func CacheKey(parts ...string) string {
	h := sha256.New()
	for i, p := range parts {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Get returns the cached value for key, if present.
func (c *Cache) Get(key string) (string, bool) {
	c.mu.Lock()
	if v, ok := c.mem[key]; ok {
		c.mu.Unlock()
		return v, true
	}
	c.mu.Unlock()

	if c.dir == "" {
		return "", false
	}
	data, err := os.ReadFile(c.path(key)) //nolint:gosec // key is hex, dir is ours
	if err != nil {
		return "", false
	}
	v := string(data)
	c.mu.Lock()
	c.mem[key] = v
	c.mu.Unlock()
	return v, true
}

// Set stores value for key in memory and (best-effort) on disk.
func (c *Cache) Set(key, value string) {
	c.mu.Lock()
	c.mem[key] = value
	c.mu.Unlock()

	_ = c.writeDisk(key, value)
}

// writeDisk persists value as <key>.md inside the cache directory.
func (c *Cache) writeDisk(key, value string) error {
	if c.dir == "" {
		return nil
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.dir, ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.WriteString(value); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), c.path(key)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// MigrateFrom copies cache entries from an older on-disk location into this
// cache (best-effort) and removes that location once drained, so caches left
// by an earlier strategy are not stranded.
func (c *Cache) MigrateFrom(legacyDir string) {
	if legacyDir == "" || legacyDir == c.dir {
		return
	}
	entries, err := os.ReadDir(legacyDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".md") {
			continue
		}
		key := strings.TrimSuffix(name, ".md")
		if _, err := os.Stat(c.path(key)); err == nil {
			continue // already cached
		}
		data, err := os.ReadFile(filepath.Join(legacyDir, name)) //nolint:gosec // name came from ReadDir
		if err != nil {
			continue
		}
		c.mu.Lock()
		c.mem[key] = string(data)
		c.mu.Unlock()
		if err := c.writeDisk(key, string(data)); err != nil {
			return
		}
	}
	_ = os.RemoveAll(legacyDir)
}

// path returns the disk file for a cache key.
func (c *Cache) path(key string) string {
	return filepath.Join(c.dir, key+".md")
}

// stateRoot returns fm's state directory: $XDG_STATE_HOME/fm, or
// $HOME/.local/state/fm, falling back to a temp directory when HOME is
// unknown. All caches live under it, one mirrored tree per project.
func stateRoot() string {
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "fm")
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return filepath.Join(h, ".local", "state", "fm")
	}
	return filepath.Join(os.TempDir(), "fm")
}

// CacheDirFor returns the AI cache directory for a project: under the state
// root, a mirror of the project path holds a .fm/ai tree, e.g.
// <state>/fm/home/user/dev/proj/.fm/ai. The project is its git root when
// start is inside a git repository, otherwise start itself — so caches are
// per-project and predictable even outside git.
func CacheDirFor(start string) string {
	key := GitRoot(start)
	if key == "" {
		abs, err := filepath.Abs(start)
		if err != nil {
			key = start
		} else {
			key = abs
		}
	}
	return filepath.Join(stateRoot(), strings.TrimPrefix(key, "/"), ".fm", "ai")
}

// LegacyCacheDirFor returns the pre-state-root cache location for a start
// path: <git-root>/.fm/ai inside a git repository, or a per-user temp
// directory outside one. MigrateFrom uses it once to rescue old entries.
func LegacyCacheDirFor(start string) string {
	if root := GitRoot(start); root != "" {
		return filepath.Join(root, ".fm", "ai")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("fm-ai-%d", os.Getuid()))
}

// GitRoot walks up from start looking for a .git directory and returns it,
// or "" when start is outside a git repository.
func GitRoot(start string) string {
	dir, err := filepath.Abs(start)
	if err != nil {
		return ""
	}
	for {
		if fi, err := os.Stat(filepath.Join(dir, ".git")); err == nil && fi.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
