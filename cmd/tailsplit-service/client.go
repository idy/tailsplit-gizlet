package main

// The daemon's control protocol, HTTP over tailsplit.sock:
//
//	GET  /v1/state[?page=1]   the State below; page=1 says the settings page is open
//	POST /v1/action           an actionRequest; answers an actionReply once the
//	                          action is done, or after actionWait with pending set
//
// Errors carry a code (errorTexts in page.go) so each client words them in its
// own language, and English detail when there is any.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/idy/tailsplit"
)

// State is what the daemon reports about the device, the connection and the
// configuration.
type State struct {
	Version   string `json:"version"`
	TailSplit string `json:"tailsplit"`
	// Config is config.yaml's path.
	Config string `json:"config"`
	// TUN is whether the kernel provides /dev/net/tun, which connecting needs.
	TUN bool `json:"tun"`
	// Known is whether a Tailscale status was read since the service started.
	Known      bool                 `json:"known"`
	Backend    string               `json:"backend,omitempty"`
	AuthURL    string               `json:"auth_url,omitempty"`
	Hostname   string               `json:"hostname"`
	Tailnet    string               `json:"tailnet,omitempty"`
	KeyExpiry  int64                `json:"key_expiry,omitempty"`
	ExitNodes  []tailsplit.ExitNode `json:"exit_nodes"`
	ExitNode   string               `json:"exit_node,omitempty"`
	ExitOnline bool                 `json:"exit_online"`
	// Want is config.yaml's app.connect_on_start, the Proxy switch.
	Want bool `json:"want"`
	// Connected is whether the engine runs, with its TUN interface.
	Connected bool `json:"connected"`
	// Busy names the actions still running: connect, discover, refresh_rules, logout.
	Busy        []string     `json:"busy,omitempty"`
	Mode        string       `json:"mode"`
	Final       string       `json:"final"`
	LANDirect   bool         `json:"lan_direct"`
	DirectIPv6  bool         `json:"direct_ipv6"`
	Source      string       `json:"source"`
	ProxyRules  []string     `json:"proxy_rules"`
	DirectRules []string     `json:"direct_rules"`
	Rules       RulesSummary `json:"rules"`
	// Upload and Download are bytes per second through the engine.
	Upload   float64 `json:"upload"`
	Download float64 `json:"download"`
	// The last ping of the exit node, when there is one.
	PingMS     float64 `json:"ping_ms,omitempty"`
	PingDirect bool    `json:"ping_direct,omitempty"`
	PingRelay  string  `json:"ping_relay,omitempty"`
	// The last background action that failed, and when (Unix seconds).
	Error   *Problem `json:"error,omitempty"`
	ErrorAt int64    `json:"error_at,omitempty"`
}

// RulesSummary describes the rule-list cache.
type RulesSummary struct {
	// Proxy counts the list's proxied domains, once a connection or an update read it.
	Proxy int `json:"proxy,omitempty"`
	// Seed is whether the cache is still the snapshot shipped in the package.
	Seed bool `json:"seed"`
	// Updated is the cache's time in Unix seconds, or the snapshot's day.
	Updated int64  `json:"updated,omitempty"`
	Date    string `json:"date,omitempty"`
}

func (s *State) busy(name string) bool {
	for _, b := range s.Busy {
		if b == name {
			return true
		}
	}
	return false
}

// Problem is a failure, as a code and optional English detail.
type Problem struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

func (p *Problem) Error() string {
	if p.Detail == "" {
		return p.Code
	}
	return p.Code + ": " + p.Detail
}

func problem(code string, err error) *Problem {
	var p *Problem
	if errors.As(err, &p) {
		return p
	}
	if err == nil {
		return &Problem{Code: code}
	}
	return &Problem{Code: code, Detail: err.Error()}
}

type actionRequest struct {
	Op    string `json:"op"` // set or press
	ID    string `json:"id"`
	Value string `json:"value,omitempty"`
}

type actionReply struct {
	Error *Problem `json:"error,omitempty"`
	// Pending says the action continues in the background; State.Busy shows it.
	Pending bool `json:"pending,omitempty"`
}

// client talks to the daemon over its socket.
type client struct {
	http *http.Client
}

var (
	// errStopped is a socket that cannot be reached: the daemon is not running.
	errStopped = errors.New("TailSplit is not running")
	// errLate is a daemon that did not answer in time.
	errLate = errors.New("TailSplit did not answer in time")
)

func newClient(socket string) *client {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socket)
	}
	return &client{http: &http.Client{Transport: &http.Transport{DialContext: dial}}}
}

func (c *client) call(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://tailsplit.sock"+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return errLate
		}
		var netErr *net.OpError
		if errors.As(err, &netErr) && netErr.Op == "dial" {
			return errStopped
		}
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		if ctx.Err() != nil {
			return errLate
		}
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the service answered %s: %s", res.Status, bytes.TrimSpace(data))
	}
	return json.Unmarshal(data, out)
}

// state reads the daemon's state; page says the settings page asks.
func (c *client) state(ctx context.Context, page bool) (*State, error) {
	path := "/v1/state"
	if page {
		path += "?page=1"
	}
	var st State
	if err := c.call(ctx, http.MethodGet, path, nil, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// action asks the daemon to set or press id, and waits for its reply.
func (c *client) action(ctx context.Context, op, id, value string) (*actionReply, error) {
	var reply actionReply
	if err := c.call(ctx, http.MethodPost, "/v1/action", actionRequest{Op: op, ID: id, Value: value}, &reply); err != nil {
		return nil, err
	}
	return &reply, nil
}

// actionWait is how long the daemon holds a reply for an action that is still
// running, within the settings helper's 16-second budget.
var actionWait = 11 * time.Second
