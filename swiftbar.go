package main

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

//go:embed swiftbar/icon.png
var swiftBarIcon []byte

func writeSwiftBar(out io.Writer) error {
	projects, err := activeProjects()
	menus := make([]string, len(projects))
	unknown := make([]bool, len(projects))
	var wg sync.WaitGroup
	for i, p := range projects {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rt, e := runtimeFor(p)
			if e != nil {
				unknown[i] = true
				return
			}
			pid, e := rt.tiltPID()
			if e != nil {
				unknown[i] = true
				return
			}
			if pid != 0 {
				menus[i] = swiftBarProject(rt)
			}
		}()
	}
	wg.Wait()
	menus = slices.DeleteFunc(menus, func(s string) bool { return s == "" })
	slices.Sort(menus)
	count := strconv.Itoa(len(menus))
	if err != nil || slices.Contains(unknown, true) {
		count = "?"
	}
	_, err = fmt.Fprintf(out, "%s | templateImage=%s width=18 height=18 dropdown=false\n---\nApri dashboard | href=http://%s/\n%s", count, base64.StdEncoding.EncodeToString(swiftBarIcon), dashboardAddr, strings.Join(menus, ""))
	return err
}

func swiftBarProject(rt *projectRuntime) string {
	var menu strings.Builder
	fmt.Fprintf(&menu, "%s\n--Dashboard del progetto | href=http://%s/projects/%s\n", rt.ID, dashboardAddr, rt.ID)
	seen := map[string]bool{}
	link := func(name, raw string) {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return
		}
		if u.Path == "" {
			u.Path = "/"
		}
		key := u.String()
		if seen[key] {
			return
		}
		seen[key] = true
		// Keep profile text and URL characters out of SwiftBar's parameter syntax.
		title := strings.ReplaceAll(strings.Join(strings.Fields(name), " "), "|", "｜")
		title = strings.TrimLeftFunc(title, func(r rune) bool { return r == '-' || unicode.IsControl(r) })
		if title == "" {
			title = u.Hostname()
		}
		safeURL := strings.NewReplacer(" ", "%20", "|", "%7C", "'", "%27", "\"", "%22", "\\", "%5C").Replace(raw)
		fmt.Fprintf(&menu, "--%s | href=%s\n", title, safeURL)
	}
	for _, name := range slices.Sorted(maps.Keys(rt.Links)) {
		link(name, rt.Links[name])
	}
	routes := rt.nativeRoutes()
	var err error
	if rt.Namespace != "" {
		routes, err = rt.sharedRoutes()
	}
	for _, host := range slices.Sorted(maps.Keys(routes)) {
		link(host, "https://"+host)
	}
	if err != nil {
		menu.WriteString("--Route non disponibili\n")
	}
	return menu.String()
}
