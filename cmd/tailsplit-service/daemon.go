package main

// The daemon. TailSplit keeps one embedded Tailscale device in
// GIZLET_STATE_DIR and lets one owner at a time open it, so the device
// operations here (signing in, listing exit nodes, connecting, pinging without
// a connection, signing out) run one at a time under dev. Connecting starts
// the TailSplit engine, which keeps the device and its TUN interface until it
// is closed.
//
// The Proxy switch is config.yaml's app.connect_on_start. While it is on and
// the device is signed in with an exit node chosen, the daemon keeps the
// engine running: it connects at start, retries a failed connection, and
// reconnects when the handheld's network interface comes back after sleep.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/idy/tailsplit"
	"gopkg.in/yaml.v3"
)

// Memory the Go runtime aims to stay under, beside games on a 1 GB handheld.
const (
	memoryLimit = 48 << 20
	gcPercent   = 25
)

var (
	// tunDevice is where the kernel offers TUN interfaces.
	tunDevice = "/dev/net/tun"
	// retryAfter is how long a wanted connection waits before trying again.
	retryAfter = 30 * time.Second
	// watchEvery is how often the daemon checks the network and pending sign-in steps.
	watchEvery = 5 * time.Second
)

type daemon struct {
	ctx      context.Context
	stateDir string
	pkgDir   string

	// dev serializes the device operations.
	dev sync.Mutex

	mu        sync.Mutex
	status    tailsplit.Status
	known     bool
	engine    *running
	busy      map[string]int
	loginStop context.CancelFunc
	loginID   int
	lastErr   *Problem
	lastErrAt time.Time
	ping      *tailsplit.ExitPingResult
	rules     RulesSummary
	// When the settings page last asked, the device was last listed and a
	// connection was last tried.
	pageAt, discoverAt, connectAt time.Time
	traffic                       trafficSample
	rate                          [2]float64
}

// running is the connected engine.
type running struct {
	engine *tailsplit.Engine
	cancel context.CancelFunc
	done   chan struct{}
	// route is the default route's interface when it connected.
	route string
}

type trafficSample struct {
	session  string
	at       time.Time
	up, down uint64
}

func runDaemon(getenv lookupFunc) error {
	stateDir, err := serviceDir(getenv, "GIZLET_STATE_DIR", "STATE_DIRECTORY")
	if err != nil {
		return err
	}
	runtimeDir, err := serviceDir(getenv, "GIZLET_RUNTIME_DIR", "RUNTIME_DIRECTORY")
	if err != nil {
		return err
	}
	socket, err := socketPath(runtimeDir)
	if err != nil {
		return err
	}
	pkg, err := packageDir(getenv)
	if err != nil {
		return err
	}
	if getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(memoryLimit)
	}
	if getenv("GOGC") == "" {
		debug.SetGCPercent(gcPercent)
	}
	for _, dir := range []string{stateDir, runtimeDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if err := ensureConfig(stateDir); err != nil {
		return fmt.Errorf("config.yaml: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	d := newDaemon(ctx, stateDir, pkg)
	if err := d.seedRules(); err != nil {
		log.Printf("the built-in rule list was not installed: %v", err)
	}
	listener, err := listen(socket)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: d.handler(), ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	log.Printf("%s %s (TailSplit %s) on %s", serviceID, packageVersion, tailsplitVersion, socket)
	go d.start()
	go d.watch()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	server.Shutdown(shutdown)
	d.shutdown()
	os.Remove(socket)
	return nil
}

func newDaemon(ctx context.Context, stateDir, pkgDir string) *daemon {
	return &daemon{ctx: ctx, stateDir: stateDir, pkgDir: pkgDir, busy: map[string]int{}}
}

// listen opens the control socket, replacing one a stopped daemon left.
func listen(socket string) (net.Listener, error) {
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

func tunAvailable() bool {
	info, err := os.Stat(tunDevice)
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// start connects when the Proxy switch is on, and otherwise reads the
// device's sign-in and exit nodes.
func (d *daemon) start() {
	config, err := loadConfig(d.stateDir)
	if err != nil {
		d.recordError(problem("config", err))
		return
	}
	if config.App.ConnectOnStart && exitNode(config) != "" && tunAvailable() {
		if d.runDevice("connect", d.connect) == nil {
			return
		}
	}
	d.runDevice("discover", d.discover)
}

func (d *daemon) shutdown() {
	d.cancelLogin()
	d.dev.Lock()
	defer d.dev.Unlock()
	if err := d.disconnect(); err != nil {
		log.Printf("disconnecting: %v", err)
	}
}

// runDevice runs a device operation, showing name as busy while it waits and runs.
func (d *daemon) runDevice(name string, op func(context.Context) error) error {
	d.setBusy(name, 1)
	defer d.setBusy(name, -1)
	d.dev.Lock()
	defer d.dev.Unlock()
	if d.ctx.Err() != nil {
		return d.ctx.Err()
	}
	err := op(d.ctx)
	if err != nil && d.ctx.Err() == nil {
		d.recordError(problem(name+"_failed", err))
	}
	return err
}

// async runs a device operation in the background and reports when it ends.
func (d *daemon) async(name string, op func(context.Context) error) <-chan error {
	done := make(chan error, 1)
	d.setBusy(name, 1)
	go func() {
		defer d.setBusy(name, -1)
		done <- d.runDevice(name, op)
	}()
	return done
}

func (d *daemon) setBusy(name string, delta int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.busy[name] += delta
	if d.busy[name] <= 0 {
		delete(d.busy, name)
	}
}

func (d *daemon) recordError(p *Problem) {
	log.Printf("%s", p.Error())
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastErr, d.lastErrAt = p, time.Now()
}

// onStatus keeps the primary device's latest status. Every connection,
// reconnection and discovery starts the device again, and until it reaches
// the control server it reports NoState, which says nothing about its
// sign-in, so that does not replace what the device last said.
func (d *daemon) onStatus(s tailsplit.Status) {
	if s.Exit != "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if loading(s.BackendState) && d.known && !loading(d.status.BackendState) {
		return
	}
	d.status, d.known = s, true
}

// loading reports whether a backend state belongs to a device that does not
// know yet whether it is signed in.
func loading(state string) bool {
	return state == "" || state == "NoState"
}

func (d *daemon) connected() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.engine != nil
}

func exitNode(config tailsplit.Config) string {
	if config.Tailscale == nil {
		return ""
	}
	return config.Tailscale.ExitNode
}

// connect starts the engine with the saved configuration; dev is held.
func (d *daemon) connect(ctx context.Context) error {
	if d.connected() {
		return nil
	}
	d.mu.Lock()
	d.connectAt = time.Now()
	d.mu.Unlock()
	if !tunAvailable() {
		return &Problem{Code: "no_tun"}
	}
	config, err := loadConfig(d.stateDir)
	if err != nil {
		return problem("config", err)
	}
	if exitNode(config) == "" {
		return &Problem{Code: "no_exit"}
	}
	config = withSiteDomains(config)
	compiled, err := tailsplit.CompileContext(ctx, config)
	if err != nil {
		return err
	}
	compiled, err = tailsplit.PrepareConnection(ctx, config, compiled, d.onStatus, nil)
	if err != nil {
		return err
	}
	engineCtx, cancel := context.WithCancel(d.ctx)
	engine, err := tailsplit.Open(engineCtx, config, compiled)
	if err != nil {
		cancel()
		return err
	}
	if err := engine.Start(); err != nil {
		engine.Close()
		cancel()
		return err
	}
	r := &running{engine: engine, cancel: cancel, done: make(chan struct{}), route: defaultRoute()}
	go func() {
		defer close(r.done)
		if err := engine.WatchStatus(engineCtx, d.onStatus); err != nil && engineCtx.Err() == nil {
			d.recordError(problem("connect_failed", err))
		}
	}()
	d.mu.Lock()
	d.engine, d.traffic, d.rate, d.lastErr = r, trafficSample{}, [2]float64{}, nil
	if info := compiled.GFWList; info != nil {
		d.rules.Proxy = info.Proxy
	}
	d.mu.Unlock()
	log.Printf("connected through %s in %s mode", exitNode(config), config.Rules.Mode)
	return nil
}

// disconnect closes the engine, removing its TUN interface and routes; dev is held.
func (d *daemon) disconnect() error {
	d.mu.Lock()
	r := d.engine
	d.engine = nil
	d.mu.Unlock()
	if r == nil {
		return nil
	}
	r.cancel()
	err := r.engine.Close()
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
	}
	log.Printf("disconnected")
	return err
}

func (d *daemon) reconnect(ctx context.Context) error {
	if err := d.disconnect(); err != nil {
		return err
	}
	return d.connect(ctx)
}

// discover reads the device's sign-in, key expiry and exit nodes without
// connecting; while connected the engine reports them already. dev is held.
func (d *daemon) discover(ctx context.Context) error {
	if d.connected() {
		return nil
	}
	config, err := loadConfig(d.stateDir)
	if err != nil {
		return problem("config", err)
	}
	err = tailsplit.DiscoverTailnet(ctx, config, d.onStatus, nil)
	d.mu.Lock()
	d.discoverAt = time.Now()
	signedOut := d.status.BackendState == "NeedsLogin"
	d.mu.Unlock()
	if signedOut {
		// Discovery only reports a signed-out device; signing in is its own action.
		return nil
	}
	return err
}

// startLogin starts signing in; the channel fires once the sign-in link is
// there, the device is signed in, or it fails.
func (d *daemon) startLogin() <-chan error {
	d.cancelLogin()
	ctx, cancel := context.WithTimeout(d.ctx, 15*time.Minute)
	d.mu.Lock()
	d.loginID++
	id := d.loginID
	d.loginStop = cancel
	d.status.AuthURL = ""
	d.mu.Unlock()
	ready := make(chan error, 1)
	var once sync.Once
	signal := func(err error) { once.Do(func() { ready <- err }) }
	go func() {
		defer cancel()
		d.dev.Lock()
		defer d.dev.Unlock()
		finish := func() bool {
			d.mu.Lock()
			defer d.mu.Unlock()
			current := d.loginID == id
			if current {
				d.loginStop = nil
			}
			return current
		}
		config, err := loadConfig(d.stateDir)
		if err != nil {
			finish()
			signal(problem("config", err))
			return
		}
		err = tailsplit.AuthenticateTailnet(ctx, config, func(s tailsplit.Status) {
			d.onStatus(s)
			if s.Exit == "" && (s.AuthURL != "" || signedIn(s.BackendState)) {
				signal(nil)
			}
		}, nil)
		current := finish()
		if err != nil {
			if current && ctx.Err() == nil {
				d.recordError(problem("login_failed", err))
			}
			if current {
				d.mu.Lock()
				d.status.AuthURL = ""
				d.mu.Unlock()
			}
			signal(problem("login_failed", err))
			return
		}
		signal(nil)
		log.Printf("signed in")
		// List the exit nodes and read the key expiry, then connect if the switch is on.
		if err := d.discover(d.ctx); err != nil {
			log.Printf("listing exit nodes after sign-in: %v", err)
		}
		if config, err := loadConfig(d.stateDir); err == nil && config.App.ConnectOnStart && exitNode(config) != "" {
			if err := d.connect(d.ctx); err != nil {
				d.recordError(problem("connect_failed", err))
			}
		}
	}()
	return ready
}

func (d *daemon) cancelLogin() {
	d.mu.Lock()
	stop := d.loginStop
	d.loginStop = nil
	d.loginID++
	d.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// signedIn reports whether a backend state belongs to a signed-in device.
func signedIn(state string) bool {
	switch state {
	case "", "NoState", "NeedsLogin", "NeedsMachineAuth":
		return false
	}
	return true
}

// logout disconnects, signs the device out of its tailnet and forgets the exit node; dev is held.
func (d *daemon) logout(ctx context.Context) error {
	if err := d.disconnect(); err != nil {
		log.Printf("disconnecting: %v", err)
	}
	config, err := loadConfig(d.stateDir)
	if err != nil {
		return problem("config", err)
	}
	if err := tailsplit.LogoutSavedTailnet(ctx, config); err != nil {
		return err
	}
	if _, err := editConfig(d.stateDir, func(doc *yaml.Node) error {
		if err := setValue(doc, "", "tailscale", "exit_node"); err != nil {
			return err
		}
		return setValue(doc, false, "app", "connect_on_start")
	}); err != nil {
		return problem("config", err)
	}
	d.mu.Lock()
	d.status, d.known, d.ping = tailsplit.Status{Event: "status", BackendState: "NeedsLogin"}, true, nil
	d.mu.Unlock()
	log.Printf("signed out")
	return nil
}

// pingExit measures the latency to the chosen exit node; dev is held.
func (d *daemon) pingExit(ctx context.Context) error {
	config, err := loadConfig(d.stateDir)
	if err != nil {
		return problem("config", err)
	}
	target := exitNode(config)
	if target == "" {
		return &Problem{Code: "no_exit"}
	}
	ctx, cancel := context.WithTimeout(ctx, tailsplit.ExitPingTimeout)
	defer cancel()
	d.mu.Lock()
	r := d.engine
	d.mu.Unlock()
	var result tailsplit.ExitPingResult
	if r != nil {
		result, err = r.engine.PingExitNode(ctx, target)
	} else {
		result, err = tailsplit.PingSavedExitNode(ctx, config, target)
	}
	if err != nil {
		return &Problem{Code: "ping_failed", Detail: tailsplit.PingErrorCode(err)}
	}
	d.mu.Lock()
	d.ping = &result
	d.mu.Unlock()
	return nil
}

// refreshRules downloads the rule list and reconnects to use it; dev is held.
func (d *daemon) refreshRules(ctx context.Context) error {
	config, err := loadConfig(d.stateDir)
	if err != nil {
		return problem("config", err)
	}
	info, err := tailsplit.RefreshRules(ctx, config, nil)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.rules = RulesSummary{Proxy: info.Proxy, Seed: false}
	d.mu.Unlock()
	if d.connected() {
		return d.reconnect(ctx)
	}
	return nil
}

// reload re-reads config.yaml and reconnects with it when connected; dev is held.
func (d *daemon) reload(ctx context.Context) error {
	config, err := loadConfig(d.stateDir)
	if err != nil {
		return problem("config", err)
	}
	if d.connected() {
		return d.reconnect(ctx)
	}
	if config.App.ConnectOnStart && exitNode(config) != "" {
		return d.connect(ctx)
	}
	return nil
}

// seedRules installs the GFWList snapshot shipped in the package as the
// rule-list cache when there is none, so Split mode works before the first update.
func (d *daemon) seedRules() error {
	config, err := loadConfig(d.stateDir)
	if err != nil || config.Rules.GFWList != "builtin" {
		return err
	}
	seed := filepath.Join(d.pkgDir, "share", "gfwlist.txt")
	cache := tailsplit.RulesCachePath(config)
	seedData, err := os.ReadFile(seed)
	if err != nil {
		return err
	}
	cacheData, err := os.ReadFile(cache)
	if errors.Is(err, os.ErrNotExist) {
		if err := writePrivate(cache, seedData); err != nil {
			return err
		}
		cacheData = seedData
	} else if err != nil {
		return err
	}
	d.mu.Lock()
	d.rules.Seed = sha256.Sum256(cacheData) == sha256.Sum256(seedData)
	d.mu.Unlock()
	return nil
}

// watch connects when the switch is on and the device is ready, reconnects
// when the network interface comes back, and re-reads the device while the
// settings page waits for an approval or for key expiry to be turned off.
func (d *daemon) watch() {
	ticker := time.NewTicker(watchEvery)
	defer ticker.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-ticker.C:
		}
		d.watchOnce()
	}
}

func (d *daemon) watchOnce() {
	config, err := loadConfig(d.stateDir)
	if err != nil {
		return
	}
	route := defaultRoute()
	d.mu.Lock()
	r := d.engine
	idle := len(d.busy) == 0 && d.loginStop == nil
	state := d.status.BackendState
	unknown := !d.known || loading(state)
	expiring := d.status.KeyExpiry != 0
	pageOpen := time.Since(d.pageAt) < 20*time.Second
	discoverDue := time.Since(d.discoverAt) >= 20*time.Second
	retryDue := time.Since(d.connectAt) >= retryAfter
	d.mu.Unlock()
	switch {
	case !idle:
	case r != nil:
		if route != "" && r.route != "" && route != r.route {
			log.Printf("the network interface changed (%s, was %s): reconnecting", route, r.route)
			d.runDevice("connect", d.reconnect)
		} else if r.route == "" && route != "" {
			d.mu.Lock()
			r.route = route
			d.mu.Unlock()
		}
	case config.App.ConnectOnStart && exitNode(config) != "" && signedIn(state) && route != "" && retryDue && tunAvailable():
		d.runDevice("connect", d.connect)
	case unknown && route != "" && discoverDue:
		// Started without a network, as at boot before the Wi-Fi joins: read the device once it has one.
		d.runDevice("discover", d.discover)
	case pageOpen && discoverDue && (state == "NeedsMachineAuth" || signedIn(state) && expiring):
		d.runDevice("discover", d.discover)
	}
}

// defaultRoute names the interface of the main table's IPv4 default route,
// with its index, which changes when the USB Wi-Fi is bound again after sleep.
func defaultRoute() string {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) >= 8 && f[1] == "00000000" && f[7] == "00000000" {
			index, _ := os.ReadFile("/sys/class/net/" + f[0] + "/ifindex")
			return f[0] + "#" + strings.TrimSpace(string(index))
		}
	}
	return ""
}

func (d *daemon) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, d.state(r.URL.Query().Get("page") == "1"))
	})
	mux.HandleFunc("POST /v1/action", func(w http.ResponseWriter, r *http.Request) {
		var req actionRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		done, err := d.act(req)
		reply := actionReply{}
		switch {
		case err != nil:
			reply.Error = problem("failed", err)
		case done != nil:
			select {
			case err := <-done:
				if err != nil {
					reply.Error = problem("failed", err)
				}
			case <-time.After(actionWait):
				reply.Pending = true
			case <-r.Context().Done():
				return
			}
		}
		writeJSON(w, reply)
	})
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// act starts what a settings row or the command line asks for. It returns a
// channel for an action that continues, or nil once the action is done.
func (d *daemon) act(req actionRequest) (<-chan error, error) {
	switch req.Op {
	case "press":
		switch {
		case req.ID == "login":
			return d.startLogin(), nil
		case req.ID == "discover":
			if d.connected() {
				return nil, nil
			}
			return d.async("discover", d.discover), nil
		case req.ID == "ping":
			return d.async("ping", d.pingExit), nil
		case req.ID == "refresh_rules":
			return d.async("refresh_rules", d.refreshRules), nil
		case req.ID == "logout":
			d.cancelLogin()
			return d.async("logout", d.logout), nil
		case req.ID == "reload":
			if _, err := loadConfig(d.stateDir); err != nil {
				return nil, problem("config", err)
			}
			return d.async("connect", d.reload), nil
		case strings.HasPrefix(req.ID, "del_proxy:"):
			return d.removeRule(true, strings.TrimPrefix(req.ID, "del_proxy:"))
		case strings.HasPrefix(req.ID, "del_direct:"):
			return d.removeRule(false, strings.TrimPrefix(req.ID, "del_direct:"))
		}
	case "set":
		return d.set(req.ID, req.Value)
	}
	return nil, &Problem{Code: "unknown", Detail: req.Op + " " + req.ID}
}

func (d *daemon) set(id, value string) (<-chan error, error) {
	switch id {
	case "connected":
		on := value == "true"
		if err := d.edit(on, "app", "connect_on_start"); err != nil {
			return nil, err
		}
		if !on {
			return d.async("connect", func(context.Context) error { return d.disconnect() }), nil
		}
		if !tunAvailable() {
			return nil, &Problem{Code: "no_tun"}
		}
		return d.async("connect", d.connect), nil
	case "exit_node":
		addr, err := netip.ParseAddr(value)
		if err != nil {
			return nil, &Problem{Code: "invalid_exit", Detail: value}
		}
		// Choosing an exit node turns the proxy on.
		if _, err := editConfig(d.stateDir, func(doc *yaml.Node) error {
			if err := setValue(doc, addr.String(), "tailscale", "exit_node"); err != nil {
				return err
			}
			return setValue(doc, true, "app", "connect_on_start")
		}); err != nil {
			return nil, problem("config", err)
		}
		if !tunAvailable() {
			return nil, &Problem{Code: "no_tun"}
		}
		return d.async("connect", d.reconnect), nil
	case "mode":
		if value != tailsplit.RoutingSplit && value != tailsplit.RoutingGlobal {
			return nil, &Problem{Code: "unknown", Detail: value}
		}
		return d.editAndApply(value, "rules", "mode")
	case "final":
		if value != "direct" && value != "proxy" {
			return nil, &Problem{Code: "unknown", Detail: value}
		}
		return d.editAndApply(value, "rules", "final")
	case "lan_direct":
		return d.editAndApply(value == "true", "rules", "global_lan_direct")
	case "direct_ipv6":
		return d.editAndApply(value == "true", "dns", "direct_ipv6")
	case "add_proxy_rule", "add_direct_rule":
		return d.addRule(id == "add_proxy_rule", value)
	case "rules_source":
		source := strings.TrimSpace(value)
		if source == "" {
			source = "builtin"
		}
		if source != "builtin" {
			u, err := url.Parse(source)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
				return nil, &Problem{Code: "invalid_source"}
			}
		}
		done, err := d.editAndApply(source, "rules", "source")
		if err == nil {
			d.mu.Lock()
			d.rules = RulesSummary{}
			d.mu.Unlock()
			d.seedRules()
		}
		return done, err
	case "hostname":
		name := strings.ToLower(strings.TrimSpace(value))
		if name != "" {
			if _, err := tailsplit.DeviceHostname(name); err != nil {
				return nil, &Problem{Code: "invalid_hostname"}
			}
		}
		return d.editAndApply(name, "tailscale", "hostname")
	}
	return nil, &Problem{Code: "unknown", Detail: "set " + id}
}

// edit sets one value in config.yaml.
func (d *daemon) edit(value any, keys ...string) error {
	if _, err := editConfig(d.stateDir, func(doc *yaml.Node) error { return setValue(doc, value, keys...) }); err != nil {
		return problem("config", err)
	}
	return nil
}

// editAndApply sets one value and reconnects to use it when connected.
func (d *daemon) editAndApply(value any, keys ...string) (<-chan error, error) {
	if err := d.edit(value, keys...); err != nil {
		return nil, err
	}
	if d.connected() {
		return d.async("connect", d.reconnect), nil
	}
	return nil, nil
}

func (d *daemon) ruleLists() (proxy, direct ruleList, err error) {
	config, err := loadConfig(d.stateDir)
	if err != nil {
		return proxy, direct, problem("config", err)
	}
	proxy = ruleList{domains: config.Rules.ProxyDomains, ips: config.Rules.ProxyIPs}
	direct = ruleList{domains: config.Rules.DirectDomains, ips: config.Rules.DirectIPs}
	return proxy, direct, nil
}

func (d *daemon) addRule(toProxy bool, input string) (<-chan error, error) {
	value, isIP, ok := parseRule(input)
	if !ok {
		return nil, &Problem{Code: "invalid_rule", Detail: input}
	}
	proxy, direct, err := d.ruleLists()
	if err != nil {
		return nil, err
	}
	if proxy.contains(value) || direct.contains(value) {
		return nil, &Problem{Code: "duplicate_rule", Detail: value}
	}
	section, list := "direct_domains", direct.domains
	switch {
	case toProxy && isIP:
		section, list = "proxy_ips", proxy.ips
	case toProxy:
		section, list = "proxy_domains", proxy.domains
	case isIP:
		section, list = "direct_ips", direct.ips
	}
	return d.editAndApply(append(slices.Clone(list), value), "rules", section)
}

func (d *daemon) removeRule(fromProxy bool, value string) (<-chan error, error) {
	proxy, direct, err := d.ruleLists()
	if err != nil {
		return nil, err
	}
	list, prefix := direct, "direct"
	if fromProxy {
		list, prefix = proxy, "proxy"
	}
	rest, found := list.without(value)
	if !found {
		return nil, &Problem{Code: "unknown", Detail: value}
	}
	if _, err := editConfig(d.stateDir, func(doc *yaml.Node) error {
		if err := setValue(doc, orEmpty(rest.domains), "rules", prefix+"_domains"); err != nil {
			return err
		}
		return setValue(doc, orEmpty(rest.ips), "rules", prefix+"_ips")
	}); err != nil {
		return nil, problem("config", err)
	}
	if d.connected() {
		return d.async("connect", d.reconnect), nil
	}
	return nil, nil
}

// state is what GET /v1/state reports; page says the settings page asks.
func (d *daemon) state(page bool) *State {
	config, configErr := loadConfig(d.stateDir)
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	if page {
		d.pageAt = now
	}
	s := d.status
	st := &State{
		Version: packageVersion, TailSplit: tailsplitVersion, Config: filepath.Join(d.stateDir, configName), TUN: tunAvailable(),
		Known: d.known, Backend: s.BackendState, AuthURL: s.AuthURL, Hostname: s.Hostname,
		Tailnet: s.NetworkName, KeyExpiry: s.KeyExpiry, ExitNodes: s.ExitNodes, ExitOnline: s.ExitOnline,
		Connected: d.engine != nil, ProxyRules: []string{}, DirectRules: []string{}, Rules: d.rules,
	}
	if st.ExitNodes == nil {
		st.ExitNodes = []tailsplit.ExitNode{}
	}
	for name := range d.busy {
		st.Busy = append(st.Busy, name)
	}
	slices.Sort(st.Busy)
	if configErr == nil {
		st.Want = config.App.ConnectOnStart
		st.ExitNode = exitNode(config)
		st.Mode, st.Final, st.LANDirect = config.Rules.Mode, config.Rules.Final, config.Rules.GlobalLANDirect
		st.DirectIPv6 = config.DNS.DirectIPv6 != nil && *config.DNS.DirectIPv6
		st.Source = config.Rules.GFWList
		if st.Source == "" && config.Rules.Source != nil {
			st.Source = *config.Rules.Source
		}
		st.ProxyRules = ruleList{domains: config.Rules.ProxyDomains, ips: config.Rules.ProxyIPs}.entries()
		st.DirectRules = ruleList{domains: config.Rules.DirectDomains, ips: config.Rules.DirectIPs}.entries()
		if st.Hostname == "" && config.Tailscale != nil {
			st.Hostname, _ = tailsplit.DeviceHostname(config.Tailscale.Hostname)
		}
		if st.Rules.Seed {
			st.Rules.Date = gfwlistDate
		} else if st.Source != "" {
			if info, err := os.Stat(tailsplit.RulesCachePath(config)); err == nil {
				st.Rules.Updated = info.ModTime().Unix()
			}
		}
	} else {
		st.Error, st.ErrorAt = problem("config", configErr), now.Unix()
	}
	if d.engine != nil {
		d.sampleTraffic(now)
		st.Upload, st.Download = d.rate[0], d.rate[1]
	}
	if d.ping != nil {
		st.PingMS, st.PingDirect, st.PingRelay = d.ping.LatencyMS, d.ping.Direct, d.ping.Relay
	}
	if d.lastErr != nil && now.Sub(d.lastErrAt) < 2*time.Minute && st.Error == nil {
		st.Error, st.ErrorAt = d.lastErr, d.lastErrAt.Unix()
	}
	return st
}

// sampleTraffic updates the upload and download rates; mu is held.
func (d *daemon) sampleTraffic(now time.Time) {
	snap := d.engine.engine.Traffic()
	var up, down uint64
	for _, c := range snap.Routes {
		up += c.UploadBytes
		down += c.DownloadBytes
	}
	prev := d.traffic
	if prev.session != snap.SessionID || prev.at.IsZero() || up < prev.up || down < prev.down {
		d.traffic, d.rate = trafficSample{snap.SessionID, now, up, down}, [2]float64{}
		return
	}
	if dt := now.Sub(prev.at).Seconds(); dt >= 1 {
		d.rate = [2]float64{float64(up-prev.up) / dt, float64(down-prev.down) / dt}
		d.traffic = trafficSample{snap.SessionID, now, up, down}
	}
}
