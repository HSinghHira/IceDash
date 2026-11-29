// Package modules lists ZimaOS's own modules, the tiles its dashboard shows
// next to the Docker apps: Photos, PeerDrop, ZVM, Module Manager and the like.
// They aren't in the app grid; each is a system extension with a manifest in
// /usr/share/casaos/modules/<name>.json (docs/HOST-NOTES.md, item 4) and its
// page under /usr/share/casaos/www/modules/<name>/.
//
// A manifest can be there without its image (icewhale_photos on the test box,
// HOST-NOTES "Modules installed"), so a module whose page isn't on disk is left out.
package modules

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Module is one module tile.
type Module struct {
	Name  string `json:"name"`  // icewhale_photos
	Title string `json:"title"` // Photos
	URL   string `json:"url"`   // /modules/icewhale_photos/index.html
	Icon  string `json:"icon,omitempty"`
}

// Lister reads the manifests.
type Lister struct {
	Manifests string // /usr/share/casaos/modules
	WWW       string // /usr/share/casaos/www, where /modules/<name>/ is served from
	Skip      []string
}

var nameRx = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type manifest struct {
	Name string `json:"name"`
	UI   struct {
		Name  string            `json:"name"`
		Title map[string]string `json:"title"`
		Show  *bool             `json:"show"`
		Entry string            `json:"entry"`
		Icon  string            `json:"icon"`
	} `json:"ui"`
}

// List returns the modules to show, sorted by title. A missing folder is no modules.
func (l *Lister) List() []Module {
	out := []Module{}
	files, _ := filepath.Glob(filepath.Join(l.Manifests, "*.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var m manifest
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if mod, ok := l.module(m, strings.TrimSuffix(filepath.Base(f), ".json")); ok {
			out = append(out, mod)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
	return out
}

func (l *Lister) module(m manifest, file string) (Module, bool) {
	name := m.UI.Name
	if name == "" {
		name = m.Name
	}
	if name == "" {
		name = file
	}
	if !nameRx.MatchString(name) || (m.UI.Show != nil && !*m.UI.Show) {
		return Module{}, false
	}
	for _, s := range l.Skip {
		if strings.EqualFold(s, name) {
			return Module{}, false
		}
	}
	entry, ok := localPath(m.UI.Entry)
	if !ok || !strings.HasPrefix(entry, "/modules/") {
		return Module{}, false
	}
	if st, err := os.Stat(filepath.Join(l.WWW, filepath.FromSlash(entry))); err != nil || st.IsDir() {
		return Module{}, false
	}
	mod := Module{Name: name, Title: title(m.UI.Title, name), URL: m.UI.Entry}
	if icon, ok := localPath(m.UI.Icon); ok {
		mod.Icon = icon
	} else if strings.HasPrefix(m.UI.Icon, "https://") {
		mod.Icon = m.UI.Icon
	}
	return mod, true
}

// localPath cleans a same-origin path; anything else (another site, "..") is refused.
func localPath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, "\\") {
		return "", false
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	c := path.Clean(p)
	return c, c != "/" && !strings.Contains(c, "..")
}

// title picks English (ZimaOS writes en_us), then any language, then the name.
func title(t map[string]string, name string) string {
	for _, k := range []string{"en_us", "en_US", "en"} {
		if v := strings.TrimSpace(t[k]); v != "" {
			return v
		}
	}
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := strings.TrimSpace(t[k]); v != "" {
			return v
		}
	}
	return name
}
