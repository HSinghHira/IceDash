// Package api is IceDash's HTTP API under /v2/icedash (PLAN.md, "Backend API").
//
// Every route except /health needs a valid session on the system (session.Middleware);
// routes that change the box are admin-only (session.RequireAdmin), and every
// POST must be same-origin (httpx.CSRF). Errors are JSON with a stable code.
package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/chicohaager/lintux-modkit/httpx"

	"github.com/HSinghHira/IceDash/internal/apps"
	"github.com/HSinghHira/IceDash/internal/catalog"
	"github.com/HSinghHira/IceDash/internal/files"
	"github.com/HSinghHira/IceDash/internal/media"
	"github.com/HSinghHira/IceDash/internal/mods"
	"github.com/HSinghHira/IceDash/internal/modules"
	"github.com/HSinghHira/IceDash/internal/notify"
	"github.com/HSinghHira/IceDash/internal/places"
	"github.com/HSinghHira/IceDash/internal/prefs"
	"github.com/HSinghHira/IceDash/internal/session"
	"github.com/HSinghHira/IceDash/internal/settings"
	"github.com/HSinghHira/IceDash/internal/storage"
	"github.com/HSinghHira/IceDash/internal/system"
	"github.com/HSinghHira/IceDash/internal/term"
	"github.com/HSinghHira/IceDash/internal/update"
)

// Route is the gateway prefix IceDash registers (measured working on 1.8.0).
const Route = "/v2/icedash"

// Updater is the self-updater (update.Manager).
type Updater interface {
	Status() update.Status
	Check(ctx context.Context) update.Status
	Apply() error
}

// Notes is the notification store (notify.Store).
type Notes interface {
	List(user string, since int64) ([]notify.View, int)
	MarkRead(user string, id int64) error
	Clear(user string) error
}

// Settings is the settings store (settings.Store).
type Settings interface {
	Get() settings.Settings
	Set(settings.Settings) error
}

// Server holds what the handlers need.
type Server struct {
	Version  string
	Arch     string
	Started  time.Time
	Verify   session.Verifier
	System   *system.Sampler
	Update   Updater
	Notes    Notes
	Settings Settings

	// Phase 2.
	Catalog *catalog.Catalog
	Apps    *apps.Manager
	// Email returns the signed-in user's email on the system, or "".
	Email func(ctx context.Context, token string) string

	// Phase 3a: the system IceDash runs on.
	Host     string // "zimaos" or "casaos"
	HostName string // "ZimaOS" or "CasaOS"
	StockURL string // where the stock dashboard is ("/" on ZimaOS, "/casaos/" on CasaOS)
	// StockNow, when set, says where it is right now (ZimaOS with the main address on: /zimaos/).
	StockNow  func() string
	SessionOn session.Options // the system's sign-in rules

	// Phase 3c: the Files app and the Terminal (nil: not offered).
	Files *files.Service
	Term  *term.Service
	// The Storage card: ZimaOS's storages with their health (nil: only the
	// disks Files finds, without health; CasaOS).
	Storage *storage.Client
	// ZimaOS's own modules (Photos, PeerDrop, ZVM…) as app tiles (nil: none; CasaOS).
	Modules *modules.Lister

	// Phase 4: themes and widgets (nil: not offered).
	Mods *mods.Service

	// Phase 5a: each user's own choices, and the system's accounts.
	Prefs *prefs.Store
	Users UsersFunc
	// Each user's wallpaper and avatar (nil: not offered).
	Media *media.Store
	// The place search for the weather location (nil: not offered).
	Places *places.Search
}

// Health is the answer of GET /v2/icedash/health. The updater and the UI poll
// it to see which version runs.
type Health struct {
	Version  string    `json:"version"`
	Arch     string    `json:"arch"`
	Started  time.Time `json:"started"`
	Host     string    `json:"host"`
	HostName string    `json:"host_name"`
	StockURL string    `json:"stock_url"`
}

// Handler returns the API with its checks in place.
func (s *Server) Handler() http.Handler {
	signedIn := session.MiddlewareFor(s.Verify, s.SessionOn)
	user := func(h http.HandlerFunc) http.Handler { return signedIn(h) }
	admin := func(h http.HandlerFunc) http.Handler { return signedIn(session.RequireAdmin(h)) }

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Route+"/health", s.health)
	mux.Handle("GET "+Route+"/system", user(s.system))
	mux.Handle("GET "+Route+"/storage", user(s.storage))
	mux.Handle("GET "+Route+"/modules", user(s.moduleList))

	mux.Handle("GET "+Route+"/notifications", user(s.notifications))
	mux.Handle("POST "+Route+"/notifications/read", user(s.markRead))
	mux.Handle("POST "+Route+"/notifications/clear", user(s.clear))

	mux.Handle("GET "+Route+"/update", user(s.updateStatus))
	mux.Handle("POST "+Route+"/update/check", admin(s.updateCheck))
	mux.Handle("POST "+Route+"/update/apply", admin(s.updateApply))

	mux.Handle("GET "+Route+"/settings", user(s.getSettings))
	mux.Handle("POST "+Route+"/settings", admin(s.setSettings))

	s.appRoutes(mux, user, admin)
	s.fileRoutes(mux, admin)
	s.modRoutes(mux, user, admin)
	s.prefsRoutes(mux, user)

	// Anything else under the route still needs a session first, so an
	// unknown path tells nothing to someone who isn't signed in.
	mux.Handle(Route+"/", user(func(w http.ResponseWriter, r *http.Request) { httpx.NotFound(w) }))
	return httpx.CSRF(mux)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	h := Health{Version: s.Version, Arch: s.Arch, Started: s.Started, Host: s.Host, HostName: s.HostName, StockURL: s.StockURL}
	if h.Host == "" {
		h.Host, h.HostName, h.StockURL = "zimaos", "ZimaOS", "/"
	}
	if s.StockNow != nil {
		h.StockURL = s.StockNow()
	}
	httpx.WriteJSON(w, http.StatusOK, h)
}

func (s *Server) system(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, s.System.Snapshot())
}

// ModulesView is the answer of GET /v2/icedash/modules.
type ModulesView struct {
	Items []modules.Module `json:"items"`
}

func (s *Server) moduleList(w http.ResponseWriter, r *http.Request) {
	out := ModulesView{Items: []modules.Module{}}
	if s.Modules != nil {
		out.Items = s.Modules.List()
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// StorageView is the answer of GET /v2/icedash/storage.
type StorageView struct {
	Pools []storage.Pool `json:"pools"`
	// Health says whether the pools carry health: ZimaOS's list does, the
	// disks Files finds on their own don't.
	Health bool `json:"health"`
}

func (s *Server) storage(w http.ResponseWriter, r *http.Request) {
	out := StorageView{Pools: []storage.Pool{}}
	if s.Storage != nil {
		if pools, err := s.Storage.Pools(r.Context()); err == nil && len(pools) > 0 {
			out.Pools, out.Health = slices.Clone(pools), true
		}
	}
	if !out.Health && s.Files != nil {
		for _, d := range s.Files.Disks() {
			kind := "disk"
			if d.Main {
				kind = "system"
			}
			out.Pools = append(out.Pools, storage.Pool{Name: d.Name, Kind: kind, Size: d.Size, Used: d.Size - d.Free, Files: d.Path})
		}
	}
	c, _ := session.FromContext(r.Context())
	for i := range out.Pools {
		p := &out.Pools[i]
		switch {
		case !c.Admin(), s.Files == nil:
			p.Files = "" // Files is for admins
		case out.Health:
			p.Files = s.Files.PathFor(p.Dir)
		}
		p.Dir = ""
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// NotificationList is the answer of GET /v2/icedash/notifications.
type NotificationList struct {
	Items  []notify.View `json:"items"`
	Unread int           `json:"unread"`
}

func username(r *http.Request) string {
	c, _ := session.FromContext(r.Context())
	return c.Username
}

func (s *Server) notifications(w http.ResponseWriter, r *http.Request) {
	var since int64
	if v := r.URL.Query().Get("since"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			httpx.WriteError(w, http.StatusBadRequest, "bad_since", "since must be a notification id")
			return
		}
		since = n
	}
	items, unread := s.Notes.List(username(r), since)
	httpx.WriteJSON(w, http.StatusOK, NotificationList{Items: items, Unread: unread})
}

func (s *Server) markRead(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int64 `json:"id"` // 0 or missing: all
	}
	if r.ContentLength != 0 && !httpx.Decode(w, r, &body) {
		return
	}
	if err := s.Notes.MarkRead(username(r), body.ID); err != nil {
		httpx.WriteErr(w, err)
		return
	}
	s.notifications(w, r)
}

func (s *Server) clear(w http.ResponseWriter, r *http.Request) {
	if err := s.Notes.Clear(username(r)); err != nil {
		httpx.WriteErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, NotificationList{Items: []notify.View{}})
}

func (s *Server) updateStatus(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, s.Update.Status())
}

func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	httpx.WriteJSON(w, http.StatusOK, s.Update.Check(ctx))
}

func (s *Server) updateApply(w http.ResponseWriter, r *http.Request) {
	switch err := s.Update.Apply(); {
	case errors.Is(err, update.ErrBusy):
		httpx.WriteError(w, http.StatusConflict, "busy", err.Error())
	case errors.Is(err, update.ErrNothingToDo):
		httpx.WriteError(w, http.StatusConflict, "nothing_to_install", err.Error())
	case err != nil:
		httpx.WriteErr(w, err)
	default:
		httpx.WriteJSON(w, http.StatusAccepted, s.Update.Status())
	}
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	v := s.Settings.Get()
	if s.Host == "casaos" {
		v.MainAddress = true
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) setSettings(w http.ResponseWriter, r *http.Request) {
	v := s.Settings.Get()
	if !httpx.Decode(w, r, &v) {
		return
	}
	if v.Zone != "" && !update.ValidZone(v.Zone) {
		httpx.WriteError(w, http.StatusBadRequest, "bad_zone", "that time zone isn't known")
		return
	}
	if s.Host == "casaos" {
		v.MainAddress = true // IceDash always has the main address there (Phase 3a)
	}
	if v.AutoInstall && v.Zone == "" {
		httpx.WriteError(w, http.StatusBadRequest, "bad_zone", "installing at night needs the time zone it counts the night in")
		return
	}
	if err := s.Settings.Set(v); err != nil {
		httpx.WriteErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}
