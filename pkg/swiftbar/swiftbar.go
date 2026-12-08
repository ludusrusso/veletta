package swiftbar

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

	"github.com/ludusrusso/veletta/pkg/dashboard"
	"github.com/ludusrusso/veletta/pkg/project"
)

//go:embed icon.png
var swiftBarIcon []byte

func Write(out io.Writer) error {
	projects, err := project.List()
	menus := make([]string, len(projects))
	unknown := make([]bool, len(projects))
	var wg sync.WaitGroup
	for i, p := range projects {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pid, e := p.Tilt().PID()
			if e != nil {
				unknown[i] = true
				return
			}
			if pid != 0 {
				menus[i] = swiftBarProject(p)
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
	_, err = fmt.Fprintf(out, "%s | templateImage=%s width=18 height=18 dropdown=false\n---\nApri dashboard | href=http://%s/\n%s", count, base64.StdEncoding.EncodeToString(swiftBarIcon), dashboard.DefaultAddr, strings.Join(menus, ""))
	return err
}

func swiftBarProject(p project.Project) string {
	var menu strings.Builder
	fmt.Fprintf(&menu, "%s\n--Dashboard del progetto | href=http://%s/projects/%s\n", p.ID, dashboard.DefaultAddr, p.ID)
	seen := map[string]bool{}
	link := func(name, raw string) {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return
		}
		if u.Path == "" {
			u.Path = "/"
		}
		if u.Port() == "443" {
			u.Host = u.Hostname()
		}
		u.Host = strings.ToLower(u.Host)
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
	for _, name := range slices.Sorted(maps.Keys(p.Links)) {
		link(name, p.Links[name])
	}
	routes, err := p.RouteDestinations()
	for _, host := range slices.Sorted(maps.Keys(routes)) {
		link(host, "https://"+host)
	}
	if err != nil {
		link(p.TiltHost(), "https://"+p.TiltHost())
		menu.WriteString("--Route non disponibili\n")
	}
	return menu.String()
}
