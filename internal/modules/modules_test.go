package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestList(t *testing.T) {
	dir := t.TempDir()
	man, www := filepath.Join(dir, "modules"), filepath.Join(dir, "www")
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	page := func(name string) { write(filepath.Join(www, "modules", name, "index.html"), "<html>") }

	write(filepath.Join(man, "icewhale_photos.json"), `{"name":"icewhale_photos","ui":{"name":"icewhale_photos","title":{"en_us":"Photos"},"show":true,
		"entry":"/modules/icewhale_photos/index.html#/","icon":"/modules/icewhale_photos/logo.svg"}}`)
	page("icewhale_photos")
	write(filepath.Join(man, "zimaos_zvm.json"), `{"name":"zimaos_zvm","ui":{"title":{"zh_cn":"虚拟机"},"entry":"/modules/zimaos_zvm/index.html","icon":"https://x.example/i.png"}}`)
	page("zimaos_zvm")
	// No page on disk: a manifest left without its image.
	write(filepath.Join(man, "zimanet.json"), `{"name":"zimanet","ui":{"title":{"en_us":"ZimaNet"},"entry":"/modules/zimanet/index.html"}}`)
	// Hidden.
	write(filepath.Join(man, "hidden.json"), `{"name":"hidden","ui":{"title":{"en_us":"Hidden"},"show":false,"entry":"/modules/hidden/index.html"}}`)
	page("hidden")
	// Skipped by name, an entry off the site, a broken file.
	write(filepath.Join(man, "icedash.json"), `{"name":"icedash","ui":{"title":{"en_us":"IceDash"},"entry":"/modules/icedash/index.html"}}`)
	page("icedash")
	write(filepath.Join(man, "evil.json"), `{"name":"evil","ui":{"title":{"en_us":"Evil"},"entry":"//evil.example/modules/x/index.html"}}`)
	write(filepath.Join(man, "up.json"), `{"name":"up","ui":{"title":{"en_us":"Up"},"entry":"/modules/../../etc/passwd"}}`)
	write(filepath.Join(man, "broken.json"), `{`)

	got := (&Lister{Manifests: man, WWW: www, Skip: []string{"icedash"}}).List()
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if m := got[0]; m.Name != "icewhale_photos" || m.Title != "Photos" || m.URL != "/modules/icewhale_photos/index.html#/" || m.Icon != "/modules/icewhale_photos/logo.svg" {
		t.Errorf("photos: %+v", m)
	}
	if m := got[1]; m.Name != "zimaos_zvm" || m.Title != "虚拟机" || m.Icon != "https://x.example/i.png" {
		t.Errorf("zvm: %+v", m)
	}
}

func TestListMissingFolder(t *testing.T) {
	if got := (&Lister{Manifests: filepath.Join(t.TempDir(), "none")}).List(); got == nil || len(got) != 0 {
		t.Errorf("got %#v", got)
	}
}
