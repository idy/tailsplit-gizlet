package main

// "tailsplit-service cli ARGS", as bin/tailsplit runs it: the command line
// over SSH, talking to the daemon like the settings page.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const cliUsage = `usage: tailsplit COMMAND

  status          the sign-in, the connection and the routing
  connect         turn the proxy on (it stays on across restarts)
  disconnect      turn the proxy off
  login           print a sign-in link to open on another device
  logout          sign this handheld out of its tailnet
  reload          read config.yaml again, reconnecting if connected
  rules refresh   download the rule list again
  config          print config.yaml's path
`

func runCLI(args []string, getenv lookupFunc, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, cliUsage)
		return 0
	}
	socket, err := clientSocket(getenv)
	if err != nil {
		fmt.Fprintln(errOut, "tailsplit:", err)
		return 1
	}
	if err := cli(newClient(socket), strings.Join(args, " "), out); err != nil {
		var p *Problem
		if errors.As(err, &p) {
			err = errors.New(describe("en", p))
		}
		if errors.Is(err, errStopped) {
			err = fmt.Errorf("TailSplit is not running. Start it with: gizlet service start %s", serviceID)
		}
		fmt.Fprintln(errOut, "tailsplit:", err)
		return 1
	}
	return 0
}

func cli(c *client, command string, out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	do := func(op, id, value string) error {
		reply, err := c.action(ctx, op, id, value)
		if err != nil {
			return err
		}
		if reply.Error != nil {
			return reply.Error
		}
		if reply.Pending {
			fmt.Fprintln(out, "still working; see tailsplit status")
		}
		return nil
	}
	switch command {
	case "status":
		st, err := c.state(ctx, false)
		if err != nil {
			return err
		}
		printStatus(out, st)
		return nil
	case "connect":
		return do("set", "connected", "true")
	case "disconnect":
		return do("set", "connected", "false")
	case "login":
		if err := do("press", "login", ""); err != nil {
			return err
		}
		st, err := c.state(ctx, false)
		if err != nil {
			return err
		}
		if st.AuthURL == "" {
			fmt.Fprintln(out, "signed in")
			return nil
		}
		fmt.Fprintln(out, "Open this link and sign in to Tailscale:")
		fmt.Fprintln(out, st.AuthURL)
		return nil
	case "logout":
		return do("press", "logout", "")
	case "reload":
		return do("press", "reload", "")
	case "rules refresh":
		return do("press", "refresh_rules", "")
	case "config":
		st, err := c.state(ctx, false)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, st.Config)
		return nil
	}
	return fmt.Errorf("unknown command %q\n%s", command, cliUsage)
}

func printStatus(out io.Writer, st *State) {
	sign := st.Backend
	if sign == "" {
		sign = "unknown"
	}
	connection := "off"
	switch {
	case st.Connected:
		connection = "connected"
	case st.Want:
		connection = "waiting to connect"
	}
	fmt.Fprintf(out, "TailSplit %s (%s %s)\n", st.TailSplit, serviceID, st.Version)
	fmt.Fprintf(out, "device:     %s (%s)\n", st.Hostname, sign)
	if st.Tailnet != "" {
		fmt.Fprintf(out, "tailnet:    %s\n", st.Tailnet)
	}
	if st.KeyExpiry != 0 {
		fmt.Fprintf(out, "expires:    %s (turn off in %s)\n", time.Unix(st.KeyExpiry, 0).Format(time.DateOnly), adminURL(st.Hostname))
	}
	if st.AuthURL != "" {
		fmt.Fprintf(out, "sign in:    %s\n", st.AuthURL)
	}
	fmt.Fprintf(out, "connection: %s\n", connection)
	if st.ExitNode != "" {
		fmt.Fprintf(out, "exit node:  %s (online: %t)\n", st.ExitNode, st.ExitOnline)
	}
	fmt.Fprintf(out, "routing:    %s, unmatched %s\n", st.Mode, st.Final)
	if !st.TUN {
		fmt.Fprintln(out, "this kernel has no /dev/net/tun: update Gizlet OS to connect")
	}
	if st.Error != nil {
		fmt.Fprintf(out, "last error: %s\n", describe("en", st.Error))
	}
}
