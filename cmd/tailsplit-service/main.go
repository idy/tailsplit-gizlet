// Command tailsplit-service is TailSplit's service on Gizlet OS.
//
// Run with no arguments, as the service's unit does, it is the daemon
// (daemon.go): it keeps TailSplit's config.yaml and this device's Tailscale
// state in GIZLET_STATE_DIR, signs the device in, and while connected runs the
// TailSplit engine, which owns a TUN interface and routes the handheld's
// traffic through the chosen exit node by GFWList and the user's rules. It
// answers on tailsplit.sock in GIZLET_RUNTIME_DIR.
//
// Run as "tailsplit-service cli ARGS", as bin/tailsplit does, it is the command
// line (cli.go). Run as "tailsplit-service settings show|set ID VALUE|press ID",
// as bin/tailsplit-settings does, it serves the launcher's settings page for
// the service (settings.go). Both talk to the daemon over its socket.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Set by scripts/build.sh.
var (
	packageVersion   = "dev"
	tailsplitVersion = "unknown"
	// The day of the GFWList snapshot shipped in share/, as YYYY-MM-DD.
	gfwlistDate = ""
)

const (
	serviceID = "io.github.idy.tailsplit"
	// Gizlet OS creates each service's runtime folder here, as systemd's RuntimeDirectory=.
	runtimeRoot = "/run/gizlet-services"
	socketName  = "tailsplit.sock"
	// sockaddr_un holds 108 bytes on Linux, including the terminating NUL.
	maxSocketPath = 107
)

type lookupFunc func(string) string

func main() {
	args := os.Args[1:]
	switch {
	case len(args) == 0:
		if err := runDaemon(os.Getenv); err != nil {
			fail(err)
		}
	case args[0] == "cli":
		os.Exit(runCLI(args[1:], os.Getenv, os.Stdout, os.Stderr))
	case args[0] == "settings":
		socket, err := clientSocket(os.Getenv)
		if err != nil {
			fail(err)
		}
		out, err := runSettings(newClient(socket), os.Getenv("GIZLET_LANG"), args[1:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if out != "" {
			fmt.Println(out)
		}
	case len(args) == 1 && (args[0] == "--version" || args[0] == "version"):
		fmt.Printf("%s %s (TailSplit %s)\n", serviceID, packageVersion, tailsplitVersion)
	default:
		fmt.Fprintf(os.Stderr, "usage: %s [cli ARGS... | settings show|set ID VALUE|press ID | --version]\n", filepath.Base(os.Args[0]))
		os.Exit(2)
	}
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "tailsplit-service: %v\n", err)
	os.Exit(1)
}

// serviceDir is the absolute folder named by the first variable set, which
// Gizlet OS (or systemd, outside Gizlet OS) provides to a service.
func serviceDir(getenv lookupFunc, names ...string) (string, error) {
	for _, name := range names {
		value := getenv(name)
		if value == "" {
			continue
		}
		// systemd lists several folders separated by colons; the first is the unit's own.
		if name != names[0] {
			value, _, _ = strings.Cut(value, ":")
		}
		if !filepath.IsAbs(value) {
			return "", fmt.Errorf("%s=%q is not an absolute path", name, value)
		}
		return filepath.Clean(value), nil
	}
	return "", fmt.Errorf("%s is not set: run TailSplit as a Gizlet service (gizlet service start %s)", names[0], serviceID)
}

// clientSocket is the daemon's socket, for programs that talk to it: in
// GIZLET_RUNTIME_DIR, or in the service's runtime folder on Gizlet OS.
func clientSocket(getenv lookupFunc) (string, error) {
	runtime := getenv("GIZLET_RUNTIME_DIR")
	if runtime == "" {
		runtime = filepath.Join(runtimeRoot, serviceID)
	} else if !filepath.IsAbs(runtime) {
		return "", fmt.Errorf("GIZLET_RUNTIME_DIR=%q is not an absolute path", runtime)
	}
	return socketPath(runtime)
}

func socketPath(runtime string) (string, error) {
	socket := filepath.Join(runtime, socketName)
	if len(socket) > maxSocketPath {
		return "", errors.New("the socket path " + socket + " is too long for a Unix socket")
	}
	return socket, nil
}

// packageDir is the installed package: GIZLET_SERVICE_DIR, or the folder above
// this program's bin/.
func packageDir(getenv lookupFunc) (string, error) {
	if dir := getenv("GIZLET_SERVICE_DIR"); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("GIZLET_SERVICE_DIR=%q is not an absolute path", dir)
		}
		return filepath.Clean(dir), nil
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", fmt.Errorf("cannot find this program: %w", err)
	}
	return filepath.Dir(filepath.Dir(exe)), nil
}
