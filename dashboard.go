package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"
)

//go:embed ui/dashboard.html
var dashboardHTML string

//go:embed ui/dashboard.css
var dashboardCSS string

type projectCard struct {
	Project
	TiltOnline bool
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
	mux.HandleFunc("GET /dashboard.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		fmt.Fprint(w, dashboardCSS)
	})
	show := func(w http.ResponseWriter, r *http.Request, message string, status int) {
		all, err := projects()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
		id := r.PathValue("id")
		page := dashboardPage{Message: message}
		for _, p := range all {
			if id != "" && p.ID != id {
				continue
			}
			card := projectCard{Project: p}
			if p.TiltPort > 0 {
				conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p.TiltPort)), 150*time.Millisecond)
				if err == nil {
					card.TiltOnline = true
					conn.Close()
				}
			}
			if id != "" {
				page.Current = &card
				page.Actions = []string{"status", "start", "stop", "terminate"}
				var custom []string
				for action := range p.Commands {
					switch action {
					case "status", "start", "stop", "terminate":
					default:
						custom = append(custom, action)
					}
				}
				sort.Strings(custom)
				page.Actions = append(page.Actions, custom...)
			}
			page.Projects = append(page.Projects, card)
		}
		if id != "" && page.Current == nil {
			http.NotFound(w, r)
			return
		}
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, page); err != nil {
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
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			mux.ServeHTTP(w, r)
		}),
	}
	log.Printf("Dashboard listening on http://%s", listener.Addr())
	return server.Serve(listener)
}
