package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/idy/tailsplit"
	"gopkg.in/yaml.v3"
)

// testDaemon is a daemon on a fresh state folder, without a TUN device, so no
// test opens the Tailscale device or the network.
func testDaemon(t *testing.T) *daemon {
	t.Helper()
	tunDevice = filepath.Join(t.TempDir(), "no-tun")
	dir := t.TempDir()
	if err := ensureConfig(dir); err != nil {
		t.Fatal(err)
	}
	pkg := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pkg, "share"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "share", "gfwlist.txt"), []byte("[AutoProxy 0.2.9]\n||example.org\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return newDaemon(ctx, dir, pkg)
}

func TestDefaultConfigLoadsAndKeepsTheLocalNetworkDirect(t *testing.T) {
	dir := t.TempDir()
	if err := ensureConfig(dir); err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if config.StateDir != dir || config.Rules.Mode != "split" || !config.Rules.GlobalLANDirect || config.App.ConnectOnStart ||
		config.Rules.GFWList != "builtin" || config.Rules.Final != "direct" || !config.TUN.Enabled || exitNode(config) != "" {
		t.Fatalf("unexpected default configuration: %+v", config)
	}
	info, err := os.Stat(filepath.Join(dir, configName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config.yaml is not private: %v %v", info.Mode(), err)
	}
}

func TestConfigFollowsTheProfileStateFolder(t *testing.T) {
	old, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, configName), defaultConfig(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensureConfig(dir); err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(dir)
	if err != nil || config.StateDir != dir {
		t.Fatalf("state_dir was not moved to %s: %v %v", dir, config.StateDir, err)
	}
}

func TestEditsKeepCommentsAndRefuseWhatTailSplitRejects(t *testing.T) {
	dir := t.TempDir()
	if err := ensureConfig(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := editConfig(dir, func(doc *yaml.Node) error {
		if err := setValue(doc, "global", "rules", "mode"); err != nil {
			return err
		}
		return setValue(doc, []string{"example.com"}, "rules", "proxy_domains")
	}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, configName))
	for _, want := range []string{"# global: all Internet traffic uses the exit node.", "mode: global", "- example.com", "# Unmatched traffic in split mode"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("config.yaml lacks %q after an edit:\n%s", want, data)
		}
	}
	before := string(data)
	if _, err := editConfig(dir, func(doc *yaml.Node) error { return setValue(doc, "nowhere", "rules", "mode") }); err == nil {
		t.Fatal("an invalid routing mode was saved")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, configName)); string(data) != before {
		t.Fatal("a refused edit changed config.yaml")
	}
}

func TestParseRule(t *testing.T) {
	for input, want := range map[string]string{
		"Example.COM":              "example.com",
		"*.example.com":            "example.com",
		".example.com.":            "example.com",
		"https://www.example.com/": "www.example.com",
		"203.0.113.7":              "203.0.113.7/32",
		"203.0.113.9/24":           "203.0.113.0/24",
		"2001:db8::1":              "2001:db8::1/128",
		"[2001:db8::1]":            "2001:db8::1/128",
	} {
		got, _, ok := parseRule(input)
		if !ok || got != want {
			t.Errorf("parseRule(%q) = %q, %t; want %q", input, got, ok, want)
		}
	}
	for _, input := range []string{"", "localhost", "exa mple.com", "-bad.com", "a..b", "ftp://", strings.Repeat("a", 300) + ".com"} {
		if got, _, ok := parseRule(input); ok {
			t.Errorf("parseRule(%q) accepted %q", input, got)
		}
	}
}

func TestRulesAreAddedAndRemovedInTheirLists(t *testing.T) {
	d := testDaemon(t)
	for _, step := range []struct{ op, id, value string }{
		{"set", "add_proxy_rule", "claude.ai"},
		{"set", "add_proxy_rule", "203.0.113.0/24"},
		{"set", "add_direct_rule", "nas.lan"},
		{"set", "add_direct_rule", "192.168.50.1"},
	} {
		if done, err := d.act(actionRequest{Op: step.op, ID: step.id, Value: step.value}); err != nil || done != nil {
			t.Fatalf("%v: %v %v", step, done, err)
		}
	}
	if _, err := d.act(actionRequest{Op: "set", ID: "add_direct_rule", Value: "CLAUDE.ai"}); err == nil || err.(*Problem).Code != "duplicate_rule" {
		t.Fatalf("a duplicate rule was accepted: %v", err)
	}
	if _, err := d.act(actionRequest{Op: "set", ID: "add_proxy_rule", Value: "not a domain"}); err == nil || err.(*Problem).Code != "invalid_rule" {
		t.Fatalf("an invalid rule was accepted: %v", err)
	}
	config, _ := loadConfig(d.stateDir)
	if !slices.Contains(config.Rules.ProxyDomains, "claude.ai") || !slices.Contains(config.Rules.ProxyIPs, "203.0.113.0/24") ||
		!slices.Contains(config.Rules.DirectDomains, "nas.lan") || !slices.Contains(config.Rules.DirectIPs, "192.168.50.1/32") {
		t.Fatalf("rules not saved in their lists: %+v", config.Rules)
	}
	if _, err := d.act(actionRequest{Op: "press", ID: "del_proxy:claude.ai"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.act(actionRequest{Op: "press", ID: "del_direct:192.168.50.1/32"}); err != nil {
		t.Fatal(err)
	}
	config, _ = loadConfig(d.stateDir)
	if slices.Contains(config.Rules.ProxyDomains, "claude.ai") || len(config.Rules.DirectIPs) != 0 || !slices.Contains(config.Rules.DirectDomains, "nas.lan") {
		t.Fatalf("rules not removed: %+v", config.Rules)
	}
	st := d.state(false)
	if !slices.Contains(st.ProxyRules, "203.0.113.0/24") || !slices.Equal(st.DirectRules, []string{"nas.lan"}) {
		t.Fatalf("state lists %v and %v", st.ProxyRules, st.DirectRules)
	}
}

func TestGizletSitesUseTheExitNodeUnlessTheUserKeepsThemDirect(t *testing.T) {
	d := testDaemon(t)
	if err := d.seedRules(); err != nil {
		t.Fatal(err)
	}
	if _, err := editConfig(d.stateDir, func(doc *yaml.Node) error {
		if err := setValue(doc, "100.64.0.10", "tailscale", "exit_node"); err != nil {
			return err
		}
		if err := setValue(doc, []string{"claude.ai", "idy.dev"}, "rules", "proxy_domains"); err != nil {
			return err
		}
		return setValue(doc, []string{"pocketlibrary.cc"}, "rules", "direct_domains")
	}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(d.stateDir, configName))
	if err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(d.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	config = withSiteDomains(config)
	if want := []string{"claude.ai", "idy.dev", "gizlet.io", "pocketlibrary.cc"}; !slices.Equal(config.Rules.ProxyDomains, want) {
		t.Fatalf("proxy domains %v, want %v", config.Rules.ProxyDomains, want)
	}
	compiled, err := tailsplit.CompileContext(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	var box struct {
		Route struct {
			Rules []struct {
				DomainSuffix []string `json:"domain_suffix"`
				Outbound     string   `json:"outbound"`
			} `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(compiled.JSON, &box); err != nil {
		t.Fatal(err)
	}
	first := map[string]string{}
	for _, rule := range box.Route.Rules {
		for _, domain := range rule.DomainSuffix {
			if _, seen := first[domain]; !seen {
				first[domain] = rule.Outbound
			}
		}
	}
	if first["gizlet.io"] == "" || first["gizlet.io"] == "direct" || first["idy.dev"] != first["gizlet.io"] {
		t.Errorf("gizlet.io and idy.dev do not use the exit node: %v", first)
	}
	if first["pocketlibrary.cc"] != "direct" {
		t.Errorf("the user's direct rule for pocketlibrary.cc lost to the built-in sites: %v", first)
	}
	if after, _ := os.ReadFile(filepath.Join(d.stateDir, configName)); string(after) != string(before) {
		t.Error("connecting wrote the built-in sites into config.yaml")
	}
}

func TestSettingsChangeConfigAndRefuseBadValues(t *testing.T) {
	d := testDaemon(t)
	for _, step := range []struct{ id, value string }{
		{"mode", "global"}, {"final", "proxy"}, {"lan_direct", "false"}, {"direct_ipv6", "true"},
		{"hostname", "Pocket-1"}, {"rules_source", "https://example.com/list.txt"}, {"connected", "false"},
	} {
		if _, err := d.act(actionRequest{Op: "set", ID: step.id, Value: step.value}); err != nil {
			t.Fatalf("set %s %s: %v", step.id, step.value, err)
		}
	}
	config, _ := loadConfig(d.stateDir)
	if config.Rules.Mode != "global" || config.Rules.Final != "proxy" || config.Rules.GlobalLANDirect || !*config.DNS.DirectIPv6 ||
		config.Tailscale.Hostname != "pocket-1" || config.Rules.GFWList != "https://example.com/list.txt" {
		t.Fatalf("settings not saved: %+v %+v", config.Rules, config.Tailscale)
	}
	for id, value := range map[string]string{"mode": "fast", "final": "elsewhere", "hostname": "not valid!", "rules_source": "http://example.com/list.txt", "exit_node": "tokyo"} {
		if _, err := d.act(actionRequest{Op: "set", ID: id, Value: value}); err == nil {
			t.Errorf("set %s %q was accepted", id, value)
		}
	}
	// Choosing an exit node saves it and turns the proxy on; without TUN it cannot connect yet.
	_, err := d.act(actionRequest{Op: "set", ID: "exit_node", Value: "100.64.0.10"})
	if p, ok := err.(*Problem); !ok || p.Code != "no_tun" {
		t.Fatalf("connecting without TUN: %v", err)
	}
	config, _ = loadConfig(d.stateDir)
	if exitNode(config) != "100.64.0.10" || !config.App.ConnectOnStart {
		t.Fatalf("the exit node was not saved with the proxy on: %+v", config.App)
	}
}

func TestSeedRulesInstallsTheSnapshotOnce(t *testing.T) {
	d := testDaemon(t)
	if err := d.seedRules(); err != nil {
		t.Fatal(err)
	}
	config, _ := loadConfig(d.stateDir)
	data, err := os.ReadFile(tailsplit.RulesCachePath(config))
	if err != nil || !strings.Contains(string(data), "example.org") || !d.state(false).Rules.Seed {
		t.Fatalf("the snapshot was not installed: %v", err)
	}
	if err := os.WriteFile(tailsplit.RulesCachePath(config), []byte("[AutoProxy 0.2.9]\n||newer.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.seedRules(); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(tailsplit.RulesCachePath(config))
	if !strings.Contains(string(data), "newer.example") || d.state(false).Rules.Seed {
		t.Fatal("an updated rule list was replaced by the snapshot")
	}
}

func rowIDs(p page) (ids []string, types []string) {
	for _, r := range p.Rows {
		ids = append(ids, r.ID)
		types = append(types, r.Type)
	}
	return ids, types
}

func findRow(p page, id string) *row {
	for i := range p.Rows {
		if p.Rows[i].ID == id {
			return &p.Rows[i]
		}
	}
	return nil
}

func TestPageWalksThroughSignInExpiryAndExitChoice(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	st := &State{TUN: true, Known: true, Backend: "NeedsLogin", Hostname: "tailsplit-gizlet-a1b2", Mode: "split", Final: "direct", Source: "builtin"}
	p := buildPage("en", st, now)
	if r := findRow(p, "login"); r == nil || r.Label != "Sign in" || p.Refresh != 5 {
		t.Fatalf("signed-out page: %+v", p)
	}
	st.AuthURL = "https://login.tailscale.com/a/1a2b3c"
	p = buildPage("zh-CN", st, now)
	if p.Rows[1].Type != "link" || p.Rows[1].URL != st.AuthURL || findRow(p, "login").Label != "重新获取登录二维码" || p.Refresh != 2 {
		t.Fatalf("sign-in code page: %+v", p)
	}
	st.AuthURL, st.Backend = "", "NeedsMachineAuth"
	p = buildPage("en", st, now)
	if p.Rows[1].Label != "Waiting for approval" || p.Rows[2].URL != adminConsole+"?q=tailsplit-gizlet-a1b2" || findRow(p, "logout") == nil {
		t.Fatalf("approval page: %+v", p)
	}
	st.Backend, st.KeyExpiry, st.Tailnet = "Running", now.AddDate(0, 6, 0).Unix(), "tail7a9c2.ts.net"
	st.ExitNodes = []tailsplit.ExitNode{{ID: "100.64.0.31", Name: "nas", Online: false}, {ID: "100.64.0.10", Name: "tokyo", Online: true}}
	p = buildPage("en", st, now)
	if p.Rows[1].Label != "This handheld's sign-in expires on 2027-06-07" || p.Rows[2].Type != "link" || !strings.Contains(p.Rows[2].URL, "q=tailsplit-gizlet-a1b2") {
		t.Fatalf("expiry rows: %+v", p.Rows[:4])
	}
	exit := findRow(p, "exit_node")
	if exit == nil || exit.Type != "select" || len(exit.Options) != 2 || exit.Options[0].Value != "100.64.0.10" || !exit.Options[1].Disabled {
		t.Fatalf("exit picker: %+v", exit)
	}
	if findRow(p, "connected") != nil {
		t.Fatal("the proxy switch is shown before an exit node is chosen")
	}
	st.KeyExpiry = 0
	p = buildPage("zh-CN", st, now)
	if p.Rows[0].Label == "登录有效期" {
		t.Fatal("the expiry code is still shown once expiry is off")
	}
	var expiry *row
	for i := range p.Rows {
		if p.Rows[i].Label == "登录有效期" && p.Rows[i].Type == "info" {
			expiry = &p.Rows[i]
		}
	}
	if expiry == nil || expiry.Value != "永不过期" {
		t.Fatalf("expiry info: %+v", expiry)
	}
}

func TestPageWhenConnected(t *testing.T) {
	now := time.Now()
	st := &State{
		TUN: true, Known: true, Backend: "Running", Hostname: "tailsplit-gizlet-a1b2", Tailnet: "tail7a9c2.ts.net",
		ExitNodes: []tailsplit.ExitNode{{ID: "100.64.0.10", Name: "tokyo", Online: true, Selected: true}},
		ExitNode:  "100.64.0.10", ExitOnline: true, Want: true, Connected: true, Mode: "split", Final: "direct", Source: "builtin",
		ProxyRules: []string{"claude.ai"}, DirectRules: []string{"nas.lan"}, Rules: RulesSummary{Seed: true, Date: "2026-12-04", Proxy: 5412},
		Upload: 18 << 10, Download: 1.2 * (1 << 20), PingMS: 42, Version: "0.1.0", TailSplit: "0.9.13",
	}
	p := buildPage("en", st, now)
	ids, _ := rowIDs(p)
	for _, want := range []string{"connected", "mode", "exit_node", "ping", "refresh_rules", "final", "direct_ipv6", "add_proxy_rule", "del_proxy:claude.ai", "add_direct_rule", "del_direct:nas.lan", "rules_source", "hostname", "discover", "logout"} {
		if !slices.Contains(ids, want) {
			t.Errorf("connected page lacks %s: %v", want, ids)
		}
	}
	if slices.Contains(ids, "lan_direct") {
		t.Error("split mode shows the local-network switch")
	}
	if r := findRow(p, "exit_node"); r.Display != "tokyo" {
		t.Errorf("exit display %q", r.Display)
	}
	data, _ := json.Marshal(p)
	for _, want := range []string{"Connected · 42 ms", "Up 18 KB/s · Down 1.2 MB/s", "5412 domains · Built-in snapshot, 2026-12-04", "gizlet.io, pocketlibrary.cc, idy.dev", "0.1.0 (TailSplit 0.9.13)"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("connected page lacks %q", want)
		}
	}
	st.Mode, st.Connected = "global", false
	st.Busy = []string{"connect"}
	p = buildPage("en", st, now)
	ids, types := rowIDs(p)
	if !slices.Contains(ids, "lan_direct") || slices.Contains(ids, "final") || !slices.Contains(types, "busy") || p.Refresh != 2 {
		t.Fatalf("global page while connecting: %v %v", ids, types)
	}
	st.TUN, st.Busy = false, nil
	st.Error, st.ErrorAt = &Problem{Code: "connect_failed", Detail: "exit offline"}, now.Unix()
	p = buildPage("en", st, now)
	if p.Rows[0].Label != "Last attempt failed" || !strings.Contains(p.Rows[0].Body, "exit offline") || p.Rows[1].Label != "Update Gizlet OS to connect" {
		t.Fatalf("notices: %+v", p.Rows[:2])
	}
}

func TestReconnectingKeepsThePageSignedIn(t *testing.T) {
	d := testDaemon(t)
	if _, err := editConfig(d.stateDir, func(doc *yaml.Node) error {
		return setValue(doc, "100.64.0.10", "tailscale", "exit_node")
	}); err != nil {
		t.Fatal(err)
	}
	signedOut := func() bool {
		p := buildPage("en", d.state(true), time.Now())
		return findRow(p, "login") != nil
	}
	reading := func() bool {
		p := buildPage("en", d.state(true), time.Now())
		_, types := rowIDs(p)
		return len(p.Rows) > 0 && p.Rows[len(p.Rows)-1].Label == "Reading TailSplit's state" && slices.Contains(types, "busy")
	}

	// A device that is still starting is neither signed in nor out.
	d.onStatus(tailsplit.Status{Event: "status", BackendState: "NoState"})
	if signedOut() || !reading() {
		t.Fatal("a starting device shows as signed out")
	}
	running := tailsplit.Status{Event: "status", BackendState: "Running", NetworkName: "tail7a9c2.ts.net", ExitNode: "tokyo", ExitOnline: true,
		ExitNodes: []tailsplit.ExitNode{{ID: "100.64.0.10", Name: "tokyo", Online: true, Selected: true}}}
	d.onStatus(running)
	if signedOut() || reading() {
		t.Fatal("a running device does not show as signed in")
	}
	// Reconnecting starts the device again: preflight and the new engine
	// report NoState, or nothing, before they reach the control server.
	for _, s := range []tailsplit.Status{
		{Event: "status", BackendState: "NoState", Phase: "preflight"},
		{Event: "status", Phase: "preflight"},
		{Event: "status", BackendState: "NoState"},
	} {
		d.onStatus(s)
		if signedOut() || reading() {
			t.Fatalf("the page left the signed-in device on %+v", s)
		}
		if st := d.state(true); st.Tailnet != "tail7a9c2.ts.net" || !st.ExitOnline || len(st.ExitNodes) != 1 {
			t.Fatalf("the device's last status was lost on %+v: %+v", s, st)
		}
	}
	// A signed-out device still says so.
	d.onStatus(tailsplit.Status{Event: "status", BackendState: "NeedsLogin"})
	if !signedOut() {
		t.Fatal("a signed-out device does not offer to sign in")
	}
}

func TestHelperTalksToTheDaemonOverItsSocket(t *testing.T) {
	d := testDaemon(t)
	socket := filepath.Join(shortTempDir(t), socketName)
	listener, err := listen(socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: d.handler()}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	d.onStatus(tailsplit.Status{Event: "status", BackendState: "NeedsLogin", Hostname: "tailsplit-test"})
	c := newClient(socket)
	out, err := runSettings(c, "en", []string{"show"})
	if err != nil {
		t.Fatal(err)
	}
	var p page
	if err := json.Unmarshal([]byte(out), &p); err != nil || findRow(p, "login") == nil {
		t.Fatalf("show: %s %v", out, err)
	}
	if _, err := runSettings(c, "en", []string{"set", "add_proxy_rule", "example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := runSettings(c, "zh-CN", []string{"set", "add_proxy_rule", "example.com"}); err == nil || err.Error() != "这条规则已经存在。" {
		t.Fatalf("duplicate rule: %v", err)
	}
	st, err := c.state(context.Background(), true)
	if err != nil || !slices.Contains(st.ProxyRules, "example.com") || st.Config != filepath.Join(d.stateDir, configName) {
		t.Fatalf("state over the socket: %+v %v", st, err)
	}
	if info, err := os.Stat(socket); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the socket is not private: %v", err)
	}
}

func TestHelperShowsStartWhenTheServiceIsStopped(t *testing.T) {
	c := newClient(filepath.Join(shortTempDir(t), socketName))
	out, err := runSettings(c, "zh-CN", []string{"show"})
	if err != nil {
		t.Fatal(err)
	}
	var p page
	if err := json.Unmarshal([]byte(out), &p); err != nil || findRow(p, "start") == nil || p.Rows[1].Label != "TailSplit 未运行" {
		t.Fatalf("stopped page: %s", out)
	}
	if _, err := runSettings(c, "en", []string{"press", "ping"}); err == nil || err.Error() != "TailSplit is not running. Start it first." {
		t.Fatalf("an action without the service: %v", err)
	}
}

// shortTempDir is a folder whose socket paths fit sockaddr_un on macOS too.
func shortTempDir(t *testing.T) string {
	dir, err := os.MkdirTemp("/tmp", "tsg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestEveryLabelHasBothLanguages(t *testing.T) {
	for key, t2 := range texts {
		if t2[0] == "" || t2[1] == "" || strings.Count(t2[0], "%") != strings.Count(t2[1], "%") {
			t.Errorf("text %q: %q / %q", key, t2[0], t2[1])
		}
	}
	for key, t2 := range errorTexts {
		if t2[0] == "" || t2[1] == "" {
			t.Errorf("error text %q is missing a language", key)
		}
	}
}

func TestDefaultRoute(t *testing.T) {
	if _, err := os.Stat("/proc/net/route"); err != nil {
		t.Skip("no /proc/net/route here")
	}
	route := defaultRoute()
	if route != "" && !strings.Contains(route, "#") {
		t.Fatalf("default route %q lacks its interface index", route)
	}
}

func TestSocketPathFitsUnixSockets(t *testing.T) {
	if _, err := socketPath("/run/gizlet-services/" + serviceID); err != nil {
		t.Fatal(err)
	}
	if _, err := socketPath("/" + strings.Repeat("x", 120)); err == nil {
		t.Fatal("a socket path too long for sockaddr_un was accepted")
	}
}

// TestWritePageFixtures writes sample pages for screenshots of the settings
// program when TAILSPLIT_PAGE_FIXTURES names a folder (see README.md).
func TestWritePageFixtures(t *testing.T) {
	dir := os.Getenv("TAILSPLIT_PAGE_FIXTURES")
	if dir == "" {
		t.Skip("TAILSPLIT_PAGE_FIXTURES is not set")
	}
	now := time.Now()
	nodes := []tailsplit.ExitNode{{ID: "100.64.0.10", Name: "tokyo-vps", Online: true}, {ID: "100.64.0.18", Name: "sg-home", Online: true}, {ID: "100.64.0.31", Name: "nas-backup"}}
	signedIn := State{TUN: true, Known: true, Backend: "Running", Hostname: "tailsplit-gizlet-a1b2", Tailnet: "tail7a9c2.ts.net", ExitNodes: nodes,
		Mode: "split", Final: "direct", Source: "builtin", Rules: RulesSummary{Seed: true, Date: "2026-12-04"}, Version: "0.1.0", TailSplit: "0.9.13",
		ProxyRules: []string{"claude.ai", "8.8.8.8/32"}, DirectRules: []string{"nas.lan"}}
	login := State{TUN: true, Known: true, Backend: "NeedsLogin", AuthURL: "https://login.tailscale.com/a/18f2c9a4d0e7", Hostname: "tailsplit-gizlet-a1b2"}
	expiry := signedIn
	expiry.KeyExpiry = now.AddDate(0, 6, 0).Unix()
	connected := signedIn
	connected.ExitNode, connected.ExitOnline, connected.Want, connected.Connected = "100.64.0.10", true, true, true
	connected.Upload, connected.Download, connected.PingMS, connected.Rules.Proxy = 18<<10, 1.2*(1<<20), 42, 5412
	for name, st := range map[string]State{"login": login, "expiry": expiry, "connected": connected} {
		for _, lang := range []string{"en", "zh-CN"} {
			data, _ := json.Marshal(buildPage(lang, &st, now))
			if err := os.WriteFile(filepath.Join(dir, name+"-"+lang+".json"), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
