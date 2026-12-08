package project

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"
)

//go:embed ui/dashboard.html
var dashboardHTML string

//go:embed ui/dashboard.css
var dashboardCSS string

//go:embed ui/vendor/htmx.min.js
var htmxJS []byte

//go:embed ui/brand/*.svg
var brandAssets embed.FS

type projectCard struct {
	Project
	ResourceSummary, CPU, Memory string
	Children                     []string
	Resources                    []resourceRow
}

type dashboardPage struct {
	Projects []projectCard
	Current  *projectCard
	Actions  []string
	Message  string
}

func localHost(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

func serveUI(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || !localHost(host) {
		return fmt.Errorf("dashboard requires a loopback address and port, got %q", addr)
	}
	tmpl, err := template.New("dashboard").Parse(dashboardHTML)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	var mux http.ServeMux
	mux.HandleFunc("GET /brand/{asset}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, brandAssets, "ui/brand/"+r.PathValue("asset"))
	})
	mux.HandleFunc("GET /htmx.min.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(htmxJS)
	})
	mux.HandleFunc("GET /dashboard.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		fmt.Fprint(w, dashboardCSS)
	})
	show := func(w http.ResponseWriter, r *http.Request, message string, status int) {
		all, err := managedProjects()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		family := func(p Project) string {
			if p.Parent != "" {
				return p.Parent
			}
			return p.ID
		}
		sort.Slice(all, func(i, j int) bool {
			a, b := all[i], all[j]
			if family(a) != family(b) {
				return family(a) < family(b)
			}
			if a.Parent != b.Parent {
				return a.Parent == ""
			}
			return a.ID < b.ID
		})
		id := r.PathValue("id")
		page := dashboardPage{Message: message}
		var observations sync.WaitGroup
		for _, p := range all {
			if id != "" && p.ID != id {
				continue
			}
			page.Projects = append(page.Projects, projectCard{Project: p})
		}
		for i := range page.Projects {
			card := &page.Projects[i]
			observations.Add(1)
			go func() { defer observations.Done(); card.observe(r.Context()) }()
		}
		observations.Wait()
		partial := r.URL.Path == "/projects/"+id+"/status"
		for i := range page.Projects {
			card := &page.Projects[i]
			p := card.Project
			if partial {
				page.Current = card
				break
			}
			if id != "" {
				var routeErr error
				card.Routes, routeErr = p.dashboardRoutes()
				if routeErr != nil {
					page.Message = routeErr.Error()
				}
				for _, other := range all {
					if other.Parent == p.ID {
						card.Children = append(card.Children, other.ID)
					}
				}
				page.Current = card
				page.Actions = []string{"status", "start", "stop", "terminate"}
				var custom []string
				for action := range p.Commands {
					custom = append(custom, action)
				}
				sort.Strings(custom)
				page.Actions = append(page.Actions, custom...)
			}
		}
		if id != "" && page.Current == nil {
			http.NotFound(w, r)
			return
		}
		var buf bytes.Buffer
		name := "dashboard"
		var data any = page
		if partial {
			name = "status"
			data = page.Current
		}
		if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		buf.WriteTo(w)
	}
	render := func(w http.ResponseWriter, r *http.Request) { show(w, r, "", http.StatusOK) }
	mux.HandleFunc("GET /{$}", render)
	mux.HandleFunc("GET /projects/{id}", render)
	mux.HandleFunc("GET /projects/{id}/status", render)
	mux.HandleFunc("POST /projects/{id}/routes", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "http://"+r.Host {
			http.Error(w, "Open the project page to add a subdomain.", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid route form.", http.StatusBadRequest)
			return
		}
		port, err := strconv.Atoi(r.PostForm.Get("port"))
		if err != nil || port < 1 || port > 65535 {
			show(w, r, "Enter a local port between 1 and 65535.", http.StatusBadRequest)
			return
		}
		if err := addRoute(r.PathValue("id"), r.PostForm.Get("label"), port); err != nil {
			show(w, r, err.Error(), http.StatusBadRequest)
			return
		}
		if r.Header.Get("HX-Request") == "true" {
			show(w, r, "", http.StatusOK)
			return
		}
		http.Redirect(w, r, "/projects/"+r.PathValue("id"), http.StatusSeeOther)
	})
	boundPort := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	server := http.Server{
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authority := url.URL{Host: r.Host}
			host, port := authority.Hostname(), authority.Port()
			if port == "" {
				port = "80"
			}
			if !localHost(host) || port != boundPort {
				http.Error(w, "Invalid dashboard host.", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			mux.ServeHTTP(w, r)
		}),
	}
	log.Printf("Dashboard listening on http://%s", listener.Addr())
	done := make(chan struct{})
	defer close(done)
	go monitorSharedRoutes(done)
	return server.Serve(listener)
}

func monitorSharedRoutes(done <-chan struct{}) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			list, err := managedProjects()
			if err != nil {
				log.Print(err)
				continue
			}
			for _, p := range list {
				if p.Namespace == "" {
					continue
				}
				err = projectRouteSync(p)
				if err != nil {
					log.Printf("routes for %s: %v", p.ID, err)
				}
			}
		}
	}
}
func projectRouteSync(p Project) error {
	err := withLockMode("project-"+p.ID, syscall.LOCK_EX|syscall.LOCK_NB, func() error {
		r, err := runtimeFor(p)
		if err != nil {
			return err
		}
		pid, err := r.tiltPID()
		if err != nil || pid == 0 {
			return err
		}
		owner, err := os.ReadFile(filepath.Join(r.dir, "tilt.pid"))
		if err != nil || string(owner) != strconv.Itoa(pid) {
			return err
		}
		return r.syncSharedRoutes()
	})
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}
	return err
}

func (p Project) dashboardRoutes() (map[string]int, error) {
	if p.Namespace == "" {
		return p.nativeRoutes(), nil
	}
	rt, err := runtimeFor(p)
	if err != nil {
		return nil, err
	}
	return rt.sharedRoutes()
}
