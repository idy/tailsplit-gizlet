package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
)

// Upstream is the pinned upstream build, from upstream.env.
type Upstream struct {
	TailsplitVersion string
	GfwlistSHA256    string
	GoVersion        string
}

func loadUpstream(file string) (Upstream, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return Upstream{}, err
	}
	values := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return Upstream{}, fmt.Errorf("%s: bad line %q", file, line)
		}
		values[key] = value
	}
	u := Upstream{TailsplitVersion: values["TAILSPLIT_VERSION"], GfwlistSHA256: values["GFWLIST_SHA256"], GoVersion: values["GO_VERSION"]}
	if u.TailsplitVersion == "" || len(u.GfwlistSHA256) != 64 || u.GoVersion == "" {
		return Upstream{}, fmt.Errorf("%s: TAILSPLIT_VERSION, GFWLIST_SHA256 and GO_VERSION are required", file)
	}
	return u, nil
}

// verify checks a built .gzl as the Store and the device read it, and checks that its
// service is built on the pinned TailSplit, with the pinned GFWList snapshot and
// every license it needs.
func verify(specPath string, upstream Upstream, file string) error {
	spec, err := loadSpec(specPath)
	if err != nil {
		return err
	}
	zr, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer zr.Close()

	contents := map[string][]byte{}
	modes := map[string]fs.FileMode{}
	for _, f := range zr.File {
		if err := checkName(f.Name); err != nil {
			return err
		}
		if _, dup := contents[f.Name]; dup {
			return fmt.Errorf("%s appears twice", f.Name)
		}
		mode := f.Mode()
		if !mode.IsRegular() || mode&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
			return fmt.Errorf("%s is not a plain regular file (%s)", f.Name, mode)
		}
		if f.Method != zip.Deflate && f.Method != zip.Store {
			return fmt.Errorf("%s uses compression method %d", f.Name, f.Method)
		}
		if f.Flags&0x1 != 0 || len(f.Extra) != 0 {
			return fmt.Errorf("%s is encrypted or has extra fields", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		contents[f.Name] = data
		modes[f.Name] = mode
	}

	var manifest Manifest
	raw, ok := contents["manifest.json"]
	if !ok {
		return fmt.Errorf("no manifest.json")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&manifest); err != nil {
		return fmt.Errorf("manifest.json: %w", err)
	}
	if len(spec.Packages) != 1 {
		return fmt.Errorf("expected one package in %s", specPath)
	}
	want := spec.manifest(spec.Packages[0], manifest.Icon)
	if !reflect.DeepEqual(manifest, want) {
		return fmt.Errorf("manifest.json does not match %s:\n got %+v\nwant %+v", specPath, manifest, want)
	}
	if manifest.Schema != 2 || manifest.Kind != "service" {
		return fmt.Errorf("manifest.json must be schema 2 with kind service")
	}
	if filepath.Base(file) != packageName(manifest) {
		return fmt.Errorf("%s should be named %s", filepath.Base(file), packageName(manifest))
	}
	if manifest.Icon != "" {
		if _, ok := contents[manifest.Icon]; !ok {
			return fmt.Errorf("the icon %s is missing", manifest.Icon)
		}
	}

	if err := verifyChecksums(contents); err != nil {
		return err
	}

	binaries := map[string]*debug.BuildInfo{}
	for _, name := range []string{manifest.Entry} {
		data, ok := contents[name]
		if !ok {
			return fmt.Errorf("%s is missing", name)
		}
		if modes[name]&0o111 == 0 {
			return fmt.Errorf("%s is not executable", name)
		}
		if err := checkELF(data, manifest.Target); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		bi, err := buildinfo.Read(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		binaries[filepath.Base(name)] = bi
	}
	if cli, ok := contents["bin/tailsplit"]; !ok || modes["bin/tailsplit"]&0o111 == 0 || !bytes.HasPrefix(cli, []byte("#!/bin/sh\n")) {
		return fmt.Errorf("bin/tailsplit is missing, not executable or not a shell script")
	}
	// It creates a TUN interface and changes routes and policy rules while connected.
	if !reflect.DeepEqual(manifest.Capabilities, []string{"CAP_NET_ADMIN"}) {
		return fmt.Errorf("manifest.json declares the capabilities %q, not [CAP_NET_ADMIN]", manifest.Capabilities)
	}
	if manifest.Settings != "bin/tailsplit-settings" {
		return fmt.Errorf("the settings program is %q, not bin/tailsplit-settings", manifest.Settings)
	}
	if data, ok := contents[manifest.Settings]; !ok || modes[manifest.Settings]&0o111 == 0 {
		return fmt.Errorf("%s is missing or not executable", manifest.Settings)
	} else if err := checkRuntimeELF(data, manifest.Target); err != nil {
		return fmt.Errorf("%s: %w", manifest.Settings, err)
	}
	if err := verifyService(binaries[filepath.Base(manifest.Entry)], upstream); err != nil {
		return fmt.Errorf("%s: %w", manifest.Entry, err)
	}
	seed, ok := contents["share/gfwlist.txt"]
	if digest := sha256.Sum256(seed); !ok || hex.EncodeToString(digest[:]) != upstream.GfwlistSHA256 {
		return fmt.Errorf("share/gfwlist.txt is missing or not the pinned GFWList snapshot")
	}
	if _, ok := contents["share/gfwlist-LICENSE.txt"]; !ok {
		return fmt.Errorf("share/gfwlist-LICENSE.txt, the GFWList snapshot's license, is missing")
	}
	for name, bi := range binaries {
		if bi.GoVersion != "go"+upstream.GoVersion {
			return fmt.Errorf("%s was built with %s, not go%s", name, bi.GoVersion, upstream.GoVersion)
		}
		if setting(bi, "CGO_ENABLED") != "0" || setting(bi, "-trimpath") != "true" {
			return fmt.Errorf("%s was not built with CGO_ENABLED=0 and -trimpath", name)
		}
		if fips := setting(bi, "GOFIPS140"); (fips != "" && fips != "off") || setting(bi, "GOEXPERIMENT") != "" {
			return fmt.Errorf("%s was built with GOFIPS140=%q GOEXPERIMENT=%q; build with neither", name, fips, setting(bi, "GOEXPERIMENT"))
		}
	}

	list, err := components(binaries)
	if err != nil {
		return err
	}
	for _, c := range list {
		found := false
		for name := range contents {
			if strings.HasPrefix(name, c.Dir+"/") && isLicenseFile(filepath.Base(name)) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("no license file for %s@%s in %s", c.Path, c.Version, c.Dir)
		}
	}
	for _, name := range []string{
		"licenses/README.md", "licenses/go/LICENSE", "licenses/go/PATENTS", "licenses/github.com/idy/tailsplit-gizlet/LICENSE", "licenses/github.com/idy/tailsplit-gizlet/NOTICE.md",
		"licenses/rust/LICENSE-MIT.txt", "licenses/rust/LICENSE-APACHE.txt", "licenses/zig/LICENSE", "licenses/zig/libunwind/LICENSE.TXT",
		"licenses/fonts/Inter/LICENSE.txt", "licenses/fonts/DroidSansFallback/LICENSE.txt", "licenses/fonts/SpaceGrotesk/LICENSE.txt",
	} {
		if _, ok := contents[name]; !ok {
			return fmt.Errorf("%s is missing", name)
		}
	}
	return verifyIndex(string(contents["licenses/README.md"]), contents)
}

// verifyIndex checks that every file the license index names is in the
// package, and that it lists the settings program's crates.
func verifyIndex(index string, contents map[string][]byte) error {
	crates := 0
	for _, line := range strings.Split(index, "\n") {
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != 5 || !strings.HasPrefix(line, "| ") || strings.TrimSpace(cells[0]) == "Component" || strings.HasPrefix(strings.TrimSpace(cells[0]), "---") {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(cells[0]), "crates.io/") {
			crates++
		}
		for _, f := range strings.Split(cells[4], ",") {
			if f = strings.TrimSpace(f); f != "" {
				if _, ok := contents["licenses/"+f]; !ok {
					return fmt.Errorf("licenses/README.md names licenses/%s, which is not in the package", f)
				}
			}
		}
	}
	if crates == 0 {
		return fmt.Errorf("licenses/README.md lists none of the settings program's crates")
	}
	return nil
}

func verifyChecksums(contents map[string][]byte) error {
	sums, ok := contents["CHECKSUMS"]
	if !ok {
		return fmt.Errorf("no CHECKSUMS")
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(string(sums), "\n"), "\n") {
		sum, name, ok := strings.Cut(line, "  ")
		if !ok {
			return fmt.Errorf("CHECKSUMS: bad line %q", line)
		}
		data, exists := contents[name]
		if !exists || name == "CHECKSUMS" {
			return fmt.Errorf("CHECKSUMS lists %s, which is not in the package", name)
		}
		if listed[name] {
			return fmt.Errorf("CHECKSUMS lists %s twice", name)
		}
		listed[name] = true
		digest := sha256.Sum256(data)
		if hex.EncodeToString(digest[:]) != sum {
			return fmt.Errorf("CHECKSUMS: %s does not match", name)
		}
	}
	for name := range contents {
		if name != "CHECKSUMS" && !listed[name] {
			return fmt.Errorf("CHECKSUMS does not list %s", name)
		}
	}
	return nil
}

// verifyService checks that the service is this repository's program, built
// for the device with TailSplit's embedded Tailscale on the pinned release.
func verifyService(bi *debug.BuildInfo, upstream Upstream) error {
	switch {
	case bi.Main.Path != "github.com/idy/tailsplit-gizlet":
		return fmt.Errorf("main module is %s, not github.com/idy/tailsplit-gizlet", bi.Main.Path)
	case bi.Path != "github.com/idy/tailsplit-gizlet/cmd/tailsplit-service":
		return fmt.Errorf("built from %s, not github.com/idy/tailsplit-gizlet/cmd/tailsplit-service", bi.Path)
	case setting(bi, "GOOS") != "linux" || setting(bi, "GOARCH") != "arm64":
		return fmt.Errorf("built for %s/%s, not linux/arm64", setting(bi, "GOOS"), setting(bi, "GOARCH"))
	case setting(bi, "-tags") != "with_gvisor":
		return fmt.Errorf("built with tags %q, not with_gvisor, which links TailSplit's Tailscale device", setting(bi, "-tags"))
	}
	for _, dep := range bi.Deps {
		if dep.Path != "github.com/idy/tailsplit" {
			continue
		}
		if dep.Replace != nil || dep.Version != "v"+upstream.TailsplitVersion {
			return fmt.Errorf("links TailSplit %s, not v%s", dep.Version, upstream.TailsplitVersion)
		}
		return nil
	}
	return fmt.Errorf("does not link github.com/idy/tailsplit")
}

func setting(bi *debug.BuildInfo, key string) string {
	for _, s := range bi.Settings {
		if s.Key == key {
			return s.Value
		}
	}
	return ""
}
