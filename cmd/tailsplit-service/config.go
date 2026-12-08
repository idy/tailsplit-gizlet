package main

// The service's configuration is TailSplit's own config.yaml in
// GIZLET_STATE_DIR, so the same file works with TailSplit's documentation and
// can be edited over SSH. The settings page changes single values in place,
// keeping the rest of the file and its comments, and refuses an edit that
// TailSplit cannot load.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/idy/tailsplit"
	"gopkg.in/yaml.v3"
)

const configName = "config.yaml"

// defaultConfig is the file a profile starts with. Global mode keeps the local
// network direct, so SSH, printers and .local names stay reachable from the
// handheld's own network whatever the mode.
func defaultConfig(stateDir string) []byte {
	return fmt.Appendf(nil, `# TailSplit on Gizlet OS. The settings page in Services edits this file. You
# can also edit it over SSH, then run: tailsplit reload
# Reference: https://github.com/idy/tailsplit/blob/main/config.example.yaml
version: 1
# Local HTTP and SOCKS5 proxy for programs that choose to use it.
listen: 127.0.0.1:17890
state_dir: %s
log_level: warn

app:
  # Connect whenever the service starts (the settings page's Proxy switch).
  connect_on_start: false
  check_for_updates: false

tailscale:
  # Empty uses tailsplit- and the handheld's name, such as tailsplit-gizlet-a1b2.
  hostname: ""
  # The exit node's Tailscale address, chosen in the settings page.
  exit_node: ""
  domains: []

dns:
  direct: system
  direct_ipv6: false
  proxy: 8.8.8.8
  fake_ip: true
  magic_domains: []

rules:
  # split: GFWList, Gizlet's sites (gizlet.io, pocketlibrary.cc, idy.dev) and
  # your proxy rules use the exit node, the rest goes direct.
  # global: all Internet traffic uses the exit node.
  mode: split
  default_exit: main
  global_exit: main
  # Global mode keeps the local network (SSH, printers, .local names) direct.
  global_lan_direct: true
  # builtin is GFWList; or an HTTPS URL of a GFWList-format list.
  source: builtin
  proxy_domains: []
  proxy_ips:
    - 8.8.8.8/32
    - 8.8.4.4/32
    - 1.1.1.1/32
    - 1.0.0.1/32
  direct_domains: []
  direct_ips: []
  # Unmatched traffic in split mode: direct or proxy.
  final: direct

tun:
  enabled: true
  mtu: 1400
`, strconv.Quote(stateDir))
}

// ensureConfig writes the default configuration on first start and points an
// existing one at this profile's state folder, which moves with the profile.
func ensureConfig(stateDir string) error {
	path := filepath.Join(stateDir, configName)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return writePrivate(path, defaultConfig(stateDir))
	} else if err != nil {
		return err
	}
	config, err := loadConfig(stateDir)
	if err != nil {
		return err
	}
	if filepath.Clean(config.StateDir) == stateDir {
		return nil
	}
	_, err = editConfig(stateDir, func(doc *yaml.Node) error {
		return setValue(doc, stateDir, "state_dir")
	})
	return err
}

// loadConfig reads config.yaml as TailSplit does.
func loadConfig(stateDir string) (tailsplit.Config, error) {
	return tailsplit.LoadWithBase(filepath.Join(stateDir, configName), stateDir)
}

// editConfig changes config.yaml with change, checks that TailSplit loads the
// result, and replaces the file only then. It returns the new configuration.
func editConfig(stateDir string, change func(doc *yaml.Node) error) (tailsplit.Config, error) {
	path := filepath.Join(stateDir, configName)
	data, err := os.ReadFile(path)
	if err != nil {
		return tailsplit.Config{}, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return tailsplit.Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return tailsplit.Config{}, fmt.Errorf("%s is not a YAML mapping", path)
	}
	if err := change(&doc); err != nil {
		return tailsplit.Config{}, err
	}
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&doc); err != nil {
		return tailsplit.Config{}, err
	}
	if err := encoder.Close(); err != nil {
		return tailsplit.Config{}, err
	}
	tmp := filepath.Join(stateDir, "."+configName+".new")
	if err := writePrivate(tmp, out.Bytes()); err != nil {
		return tailsplit.Config{}, err
	}
	config, err := tailsplit.LoadWithBase(tmp, stateDir)
	if err != nil {
		os.Remove(tmp)
		return tailsplit.Config{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return tailsplit.Config{}, err
	}
	return config, nil
}

// setValue sets the value at keys, creating mappings on the way, and keeps the
// comments of the key and of the value it replaces.
func setValue(doc *yaml.Node, value any, keys ...string) error {
	node := doc.Content[0]
	for i, key := range keys {
		if node.Kind != yaml.MappingNode {
			return fmt.Errorf("%v is not a mapping", keys[:i])
		}
		var next *yaml.Node
		for j := 0; j+1 < len(node.Content); j += 2 {
			if node.Content[j].Value == key {
				next = node.Content[j+1]
				break
			}
		}
		if next == nil {
			next = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, next)
		}
		if i == len(keys)-1 {
			var replacement yaml.Node
			if err := replacement.Encode(value); err != nil {
				return err
			}
			replacement.HeadComment, replacement.LineComment, replacement.FootComment = next.HeadComment, next.LineComment, next.FootComment
			if replacement.Kind == yaml.SequenceNode && len(replacement.Content) == 0 {
				replacement.Style = yaml.FlowStyle
			}
			*next = replacement
			return nil
		}
		node = next
	}
	return errors.New("no key to set")
}

// writePrivate writes data to path, readable only by its owner.
func writePrivate(path string, data []byte) error {
	tmp := path + ".part"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
