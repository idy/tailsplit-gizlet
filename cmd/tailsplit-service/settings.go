package main

// "tailsplit-service settings show|set ID VALUE|press ID", as
// bin/tailsplit-settings runs it: reads the daemon's state as the page in
// page.go, or carries out a row's action, within the launcher's budget.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// commandBudget bounds each settings command, inside the settings program's 25 seconds.
var commandBudget = 16 * time.Second

// startService starts this service as the launcher's Running switch does.
var startService = func(ctx context.Context) error {
	gizlet, err := exec.LookPath("gizlet")
	if err != nil {
		gizlet = "/usr/bin/gizlet"
	}
	out, err := exec.CommandContext(ctx, gizlet, "service", "start", serviceID).CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
			return errors.New(strings.TrimPrefix(last, "gizlet: "))
		}
		return err
	}
	return nil
}

// runSettings carries out a settings command and returns what to print.
func runSettings(c *client, lang string, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandBudget)
	defer cancel()
	fail := func(err error) error {
		var p *Problem
		switch {
		case errors.Is(err, errStopped):
			p = &Problem{Code: "stopped"}
		case errors.Is(err, errLate):
			p = &Problem{Code: "late"}
		case errors.As(err, &p):
		default:
			return err
		}
		return errors.New(describe(lang, p))
	}
	switch {
	case len(args) == 1 && args[0] == "show":
		st, err := c.state(ctx, true)
		var pg page
		switch {
		case errors.Is(err, errStopped):
			pg = stoppedPage(lang)
		case err != nil:
			return "", fail(err)
		default:
			pg = buildPage(lang, st, time.Now())
		}
		data, err := json.Marshal(pg)
		return string(data), err
	case len(args) == 2 && args[0] == "press" && args[1] == "start":
		if err := startService(ctx); err != nil {
			return "", errors.New(text(lang, "err.start") + err.Error())
		}
		return "", nil
	case len(args) == 2 && args[0] == "press", len(args) == 3 && args[0] == "set":
		value := ""
		if len(args) == 3 {
			value = args[2]
		}
		reply, err := c.action(ctx, args[0], args[1], value)
		if err != nil {
			return "", fail(err)
		}
		if reply.Error != nil {
			return "", fail(reply.Error)
		}
		return "", nil
	}
	return "", fmt.Errorf("unknown settings command %q", strings.Join(args, " "))
}
