//go:build linux

// Command icedash is IceDash's backend: a small service on loopback behind
// the system's gateway. On ZimaOS it is a module beside the stock dashboard
// (route /v2/icedash); on CasaOS it takes over the main address and keeps the
// stock UI at /casaos/ (PLAN.md, Phase 3a).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // zone names for the night window, whatever the box has

	"github.com/chicohaager/lintux-modkit/auth"
	"github.com/chicohaager/lintux-modkit/gateway"
	"github.com/chicohaager/lintux-modkit/httpx"
	"github.com/chicohaager/lintux-modkit/watchdog"
	"github.com/chicohaager/lintux-modkit/ysk"

	"github.com/HSinghHira/IceDash/internal/api"
	"github.com/HSinghHira/IceDash/internal/apps"
	"github.com/HSinghHira/IceDash/internal/casa"
	"github.com/HSinghHira/IceDash/internal/catalog"
	"github.com/HSinghHira/IceDash/internal/creds"
	"github.com/HSinghHira/IceDash/internal/files"
	"github.com/HSinghHira/IceDash/internal/home"
	"github.com/HSinghHira/IceDash/internal/host"
	"github.com/HSinghHira/IceDash/internal/media"
	"github.com/HSinghHira/IceDash/internal/mods"
	"github.com/HSinghHira/IceDash/internal/modules"
	"github.com/HSinghHira/IceDash/internal/notify"
	"github.com/HSinghHira/IceDash/internal/places"
	userprefs "github.com/HSinghHira/IceDash/internal/prefs"
	"github.com/HSinghHira/IceDash/internal/session"
	"github.com/HSinghHira/IceDash/internal/settings"
	"github.com/HSinghHira/IceDash/internal/state"
	"github.com/HSinghHira/IceDash/internal/storage"
	"github.com/HSinghHira/IceDash/internal/system"
	"github.com/HSinghHira/IceDash/internal/term"
	"github.com/HSinghHira/IceDash/internal/update"
	"github.com/HSinghHira/IceDash/internal/zima"
)

// Set at build time (Makefile LDFLAGS).
var (
	version = "0.0.0-dev"
	// broken=1 makes a test image for the rollback check (acceptance check 9):
	// the service exits at once, so the updater must put the previous one back.
	broken = ""
)

const (
	service            = "icedash"
	binary             = "/usr/bin/icedash"
	staticDir          = "/usr/share/casaos/www/modules/icedash"
	defaultRuntimePath = "/var/run/casaos"
	// CasaOS layout (PLAN.md, Phase 3a, "Install, update and uninstall").
	casaHome = "/opt/icedash"
)

func main() {
	log.SetFlags(0) // journald adds the time
	runtimePath := defaultRuntimePath
	if p := os.Getenv("CASAOS_RUNTIME_PATH"); p != "" {
		runtimePath = p
	}
	kind := host.Detect("/etc/os-release", runtimePath)
	if len(os.Args) == 2 && os.Args[1] == "--uninstall" {
		uninstall(kind, runtimePath)
		return
	}
	log.Printf("[icedash] starting v%s on %s", version, kind.Name())
	if broken == "1" {
		log.Fatalf("[icedash] this is a deliberately broken test build; exiting")
	}

	// Everything IceDash writes lives here; without a safe folder, stop.
	if err := state.Ensure(state.Dir); err != nil {
		log.Fatalf("[icedash] %v", err)
	}
	// A sysext service isn't started at boot on its own (measured on 1.8.0):
	// the watchdog units in /etc/systemd/system start it. On CasaOS the unit
	// is enabled normally.
	if kind == host.ZimaOS {
		if err := watchdog.Install(watchdog.Options{Service: service, Binary: binary}); err != nil {
			log.Printf("[icedash] boot watchdog: %v", err)
		}
	}
	var verify session.Verifier = auth.NewVerifier(auth.JWKSResolver(runtimePath))
	if os.Getenv("ICEDASH_DISABLE_AUTH") == "1" {
		log.Printf("[icedash] WARNING: sign-in checks disabled by ICEDASH_DISABLE_AUTH")
		verify = session.Disabled{}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	sampler := system.New()
	go sampler.Run(ctx, 2*time.Second)

	notes, err := notify.Open(filepath.Join(state.Dir, "notifications.json"))
	if err != nil {
		log.Fatalf("[icedash] notifications: %v", err)
	}
	prefs := settings.Open(filepath.Join(state.Dir, "settings.json"))
	web := &http.Client{Timeout: 10 * time.Minute}
	upd := &update.Manager{
		Version: version,
		Arch:    runtime.GOARCH,
		Dir:     filepath.Join(state.Dir, "self-update"),
		ExtDir:  "/var/lib/extensions",
		Root:    "/",
		GitHub:  update.GitHub{API: "https://api.github.com", Repo: update.Repo, HTTP: &http.Client{Timeout: 30 * time.Second}},
		HTTP:    web,
		Run:     run,
		Notify:  notes,
	}
	if kind == host.CasaOS {
		// No module system and no dashboard card on CasaOS (measured on 0.4.15).
		upd.Layout, upd.Home = update.LayoutFolder, casaHome
	} else {
		upd.Card = dashCard{ysk.Notifier{BusURLFile: ysk.DefaultBusURLFile}}
	}

	// Phase 2: IceStore inside IceDash.
	cat := &catalog.Catalog{HTTP: &http.Client{Timeout: 30 * time.Second}, Cache: filepath.Join(state.Dir, "catalog.json")}
	var appMgmt apps.Zima = &zima.Client{}
	if kind == host.CasaOS {
		c := casa.New()
		go c.Listen(ctx)
		appMgmt = c
	}
	mgr := &apps.Manager{
		Catalog: cat,
		Zima:    appMgmt,
		Creds:   &creds.Reader{},
		Notify:  notes,
		State:   filepath.Join(state.Dir, "apps.json"),
		Docker:  &apps.DockerAPI{},
		// Night app updates wait for IceDash's own install, and it for them.
		SelfBusy: func() bool { return upd.Status().State == update.StateInstalling },
	}
	upd.Wait = mgr.Busy
	var nightLock sync.Mutex // one night start at a time: IceDash's own or an app's
	upd.NightLock, mgr.NightLock = &nightLock, &nightLock
	go mgr.Watch(ctx)

	srv := &api.Server{
		Version:  version,
		Arch:     runtime.GOARCH,
		Started:  time.Now().UTC(),
		Verify:   verify,
		System:   sampler,
		Update:   upd,
		Notes:    notes,
		Settings: prefs,
		Catalog:  cat,
		Apps:     mgr,
		Email:    accountEmail,
		Host:     string(kind),
		HostName: kind.Name(),
		StockURL: "/",
		// Phase 3c: Files under /DATA and the Terminal, admins only.
		Files: &files.Service{Root: "/DATA"},
		Term:  &term.Service{Check: term.GatewayPassword("http://127.0.0.1"), Dir: "/DATA"},
		// Phase 4: themes and widgets from collections on GitHub.
		Mods: &mods.Service{
			Dir:      filepath.Join(state.Dir, "mods"),
			State:    filepath.Join(state.Dir, "mods.json"),
			Cache:    filepath.Join(state.Dir, "mods-collections.json"),
			HTTP:     &http.Client{Timeout: 60 * time.Second},
			AllowURL: mods.AllowedURL,
		},
		// Phase 5a: each user's choices, and the accounts for the Users page.
		Prefs: userprefs.Open(filepath.Join(state.Dir, "prefs.json")),
		Users: accounts,
		Media: &media.Store{Dir: filepath.Join(state.Dir, "media")},
		// The weather location's place search (Open-Meteo, as the widget uses).
		Places: &places.Search{HTTP: &http.Client{Timeout: 10 * time.Second}},
	}
	if kind != host.CasaOS {
		// ZimaOS's storages (RAID pools and all), with their health; Files
		// shows any the mount table scan misses.
		srv.Storage = &storage.Client{Gateway: "http://127.0.0.1"}
		srv.Files.Storages = srv.Storage.Dirs
		// ZimaOS's own modules as app tiles; IceDash itself isn't one.
		srv.Modules = &modules.Lister{Manifests: "/usr/share/casaos/modules", WWW: "/usr/share/casaos/www", Skip: []string{"icedash"}}
	}
	if kind == host.CasaOS {
		srv.StockURL = casa.StockPath
		srv.SessionOn = session.Options{System: "CasaOS", EveryoneAdmin: true}
	}

	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("[icedash] %v", err)
	}
	log.Printf("[icedash] listening on http://%s", listener.Addr())
	target := "http://" + listener.Addr().String()
	// Only once the gateway forwards to this process does it count as
	// started for a waiting swap script; then the script's result is read.
	var keeper *casa.Keeper
	if kind == host.CasaOS {
		keeper = &casa.Keeper{RuntimePath: runtimePath, Target: target}
		go keeper.Run(ctx, func() { go upd.Resume(ctx) })
	} else {
		go func() {
			if registerRoute(ctx, runtimePath, target) {
				upd.Resume(ctx)
			}
		}()
		// Phase 5b: the main address, while an admin has it on.
		go keepMainAddress(ctx, runtimePath, prefs, notes)
	}
	// First check 2 minutes after start (the gateway and /DATA come late at
	// boot), then every 6 hours, while "Check for updates automatically" is on.
	go upd.Loop(ctx, func() bool { return prefs.Get().AutoCheck }, 2*time.Minute, 6*time.Hour)
	// Phase 5a: "Install updates at night", 02:00 to 05:00 in the saved zone.
	go upd.NightLoop(ctx, func() (bool, string) { p := prefs.Get(); return p.AutoInstall, p.Zone }, time.Now)
	// Apps with "Update at night" on, in the same window and zone.
	go mgr.NightLoop(ctx, func() string { return prefs.Get().Zone }, time.Now)

	dir := staticDir
	if kind == host.CasaOS {
		dir = filepath.Join(casaHome, "current", "web")
	}
	if d := os.Getenv("ICEDASH_STATIC_DIR"); d != "" {
		dir = d
	}
	inner := httpx.Static("/modules/icedash/", dir, srv.Handler())
	logged := httpx.Logging(service, 1<<20)(inner)
	// Uploads are the one body that may be larger than 1 MB.
	uploads := httpx.Logging(service, math.MaxInt64)(inner)
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == api.UploadPath {
			uploads.ServeHTTP(w, r)
			return
		}
		logged.ServeHTTP(w, r)
	})
	if kind == host.CasaOS {
		// The stock UI's own files pass through unlogged.
		handler = &casa.Front{RuntimePath: runtimePath, Next: handler}
	} else {
		// Phase 5b: with the main address on, the stock dashboard is at /index.html.
		srv.StockNow = func() string {
			if prefs.Get().MainAddress {
				return home.StockPath
			}
			return "/"
		}
	}
	hs := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		log.Printf("[icedash] shutting down")
		if keeper != nil {
			// Give "/" back to the stock UI; the next start takes it again.
			rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := keeper.Restore(rctx); err != nil {
				log.Printf("[icedash] giving / back to CasaOS: %v", err)
			}
			cancel()
		} else if prefs.Get().MainAddress {
			// Give "/" back to ZimaOS, so a stopped or removed IceDash never
			// leaves "/" redirecting to files that are gone. The next start
			// takes it again within 2 s.
			rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := (&home.Caddy{}).Remove(rctx); err != nil {
				log.Printf("[icedash] giving / back to ZimaOS: %v", err)
			}
			cancel()
		}
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	if err := hs.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("[icedash] %v", err)
	}
}

// uninstall undoes what IceDash set up outside its own files. On ZimaOS: the
// boot watchdog units in /etc/systemd/system, which `zpkg remove` doesn't
// know about, so uninstall.sh runs `icedash --uninstall` first. On CasaOS:
// "/" goes back to the stock UI (uninstall.sh runs this).
func uninstall(kind host.Kind, runtimePath string) {
	if kind == host.CasaOS {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := (&casa.Keeper{RuntimePath: runtimePath}).Restore(ctx); err != nil {
			log.Fatalf("[icedash] giving / back to CasaOS: %v", err)
		}
		log.Printf("[icedash] the CasaOS dashboard is back at /")
		return
	}
	if err := watchdog.Uninstall(watchdog.Options{Service: service, Binary: binary}); err != nil {
		log.Fatalf("[icedash] removing the boot watchdog: %v", err)
	}
	// Stop the service first: while it runs with the main address on, it puts
	// the "/" route back within 10 s, and after `zpkg remove` that route
	// would send "/" to files that are gone (a 404 at the server's address).
	if out, err := exec.Command("systemctl", "stop", service).CombinedOutput(); err != nil {
		log.Printf("[icedash] stopping %s: %v %s", service, err, strings.TrimSpace(string(out)))
	}
	log.Printf("[icedash] boot watchdog removed; now run: zpkg remove icedash")
	// Phase 5b: give "/" back to ZimaOS (none there is fine).
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := (&home.Caddy{}).Remove(ctx); err != nil {
		log.Printf("[icedash] giving / back to ZimaOS: %v (a restart of the gateway or the server does it too)", err)
	}
}

// keepMainAddress gives ZimaOS's "/" to IceDash while the setting is on
// (PLAN.md 5b.1): a route of IceDash's own in the gateway's Caddy, added
// through its admin socket, that redirects exactly "/" to /modules/icedash/.
// The gateway reloads Caddy whenever its routes change, which drops the
// route, so it is put back within 10 s. The first time, it checks through
// the gateway that "/" answers with IceDash's redirect; if not, it turns the
// setting off and says so. Off removes the route within 2 s.
func keepMainAddress(ctx context.Context, runtimePath string, prefs *settings.Store, notes *notify.Store) {
	c := &home.Caddy{}
	k := &casa.Keeper{RuntimePath: runtimePath}
	was, checked, tick := false, false, 0
	first := true
	for {
		on := prefs.Get().MainAddress
		switch {
		case on && (!was || tick%5 == 0):
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			base := k.Gateway(cctx)
			port := "80"
			if i := strings.LastIndex(base, ":"); i > len("http:") {
				port = base[i+1:]
			}
			err := c.Apply(cctx, port)
			if err == nil && !checked {
				if err = home.Check(cctx, base, nil); err == nil {
					checked = true
					log.Printf("[icedash] main address: / opens IceDash; the ZimaOS dashboard is at %s", home.StockPath)
				}
			}
			cancel()
			if err != nil && !checked {
				turnOffMainAddress(c, prefs, notes, err)
				on = false
			} else if err != nil {
				log.Printf("[icedash] main address: %v", err)
			}
		case !on && (was || first):
			// Off, or off since the last start: ZimaOS gets "/" back now.
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			if err := c.Remove(cctx); err != nil && !first {
				log.Printf("[icedash] main address: giving / back: %v", err)
			} else if was {
				log.Printf("[icedash] main address: / is the ZimaOS dashboard again")
			}
			cancel()
			checked = false
		}
		was, first = on, false
		tick++
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func turnOffMainAddress(c *home.Caddy, prefs *settings.Store, notes *notify.Store, why error) {
	log.Printf("[icedash] main address: %v; turning it off", why)
	rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = c.Remove(rctx)
	cancel()
	v := prefs.Get()
	v.MainAddress = false
	_ = prefs.Set(v)
	_, _, _ = notes.Add(notify.Notification{Kind: "main_address_failed", Title: "IceDash couldn't open at this address",
		Body: "ZimaOS kept its own dashboard at this server's address, so IceDash is still at /modules/icedash/. Nothing else changed."})
}

// registerRoute retries for two minutes: the gateway needs ~45 s after boot,
// and a route posted before it listens is lost (lintux-modkit, measured on
// 1.7.1). The route list lives in /run, so this runs on every start.
func registerRoute(ctx context.Context, runtimePath, target string) bool {
	for i := 1; i <= 60; i++ {
		err := gateway.Register(ctx, runtimePath, api.Route, target, 10*time.Second)
		if err == nil {
			log.Printf("[icedash] gateway route registered: %s -> %s", api.Route, target)
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		log.Printf("[icedash] gateway route attempt %d: %v", i, err)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(2 * time.Second):
		}
	}
	log.Printf("[icedash] gave up registering the gateway route")
	return false
}

// run runs a host command for the updater (unsquashfs, systemd-run).
func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// dashCard is the "update available" card on the stock ZimaOS dashboard,
// through lintux-modkit's ysk (the message bus). Its button opens IceDash.
type dashCard struct{ n ysk.Notifier }

const cardID = "icedash-update"

func (c dashCard) Show(ctx context.Context, v string) error {
	return c.n.Show(ctx, ysk.NewCard(cardID, "IceDash", "/modules/icedash/appicon.svg",
		"IceDash "+v+" is ready to install.", "Open IceDash", "modules/icedash/index.html"))
}

func (c dashCard) Withdraw(ctx context.Context) error { return c.n.Withdraw(ctx, cardID) }

// accountEmail reads the signed-in user's email from ZimaOS (empty on the
// measured box, so it often fills in nothing).
func accountEmail(ctx context.Context, token string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/v1/users/current", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	var v struct {
		Data struct {
			Email string `json:"email"`
		} `json:"data"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&v) != nil {
		return ""
	}
	return v.Data.Email
}

// accounts lists the system's users for the Users page: ZimaOS answers
// GET /v1/users/ (members too); CasaOS has no list (404) and one account,
// the admin, read from /v1/users/current (HOST-NOTES, Phase 5a).
func accounts(ctx context.Context, token string) ([]api.Account, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	type user struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	get := func(path string, out any) (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1"+path, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return res.StatusCode, nil
		}
		return res.StatusCode, json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
	}
	var list struct {
		Data []user `json:"data"`
	}
	code, err := get("/v1/users/", &list)
	if err != nil {
		return nil, err
	}
	if code == http.StatusNotFound {
		var one struct {
			Data user `json:"data"`
		}
		if code, err = get("/v1/users/current", &one); err != nil {
			return nil, err
		}
		list.Data = []user{one.Data}
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("users: %d", code)
	}
	out := make([]api.Account, 0, len(list.Data))
	for _, u := range list.Data {
		if u.Username != "" {
			out = append(out, api.Account{Name: u.Username, Admin: u.Role == "admin"})
		}
	}
	return out, nil
}
