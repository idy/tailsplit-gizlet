package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"testing"
)

// tinyELF is a minimal 64-bit little-endian ELF header for machine, with one
// program header of type progType when progType is nonzero.
func tinyELF(machine uint16, progType uint32) []byte {
	var b bytes.Buffer
	b.Write([]byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	phnum := uint16(0)
	if progType != 0 {
		phnum = 1
	}
	binary.Write(&b, binary.LittleEndian, struct {
		Type, Machine                       uint16
		Version                             uint32
		Entry, Phoff, Shoff                 uint64
		Flags                               uint32
		Ehsize, Phentsize, Phnum, Shentsize uint16
		Shnum, Shstrndx                     uint16
	}{2, machine, 1, 0x400000, 64, 0, 0, 64, 56, phnum, 64, 0, 0})
	if progType != 0 {
		binary.Write(&b, binary.LittleEndian, struct {
			Type, Flags                             uint32
			Off, Vaddr, Paddr, Filesz, Memsz, Align uint64
		}{Type: progType})
	}
	return b.Bytes()
}

func writeFile(t *testing.T, name string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, mode); err != nil {
		t.Fatal(err)
	}
}

const testSpec = `id = "io.gizlet.example"
name = "Example"
version = "1.2.3"
kind = "service"
icon = "store/icon.png"

[[packages]]
target = "aarch64-unknown-linux-gnu"
tier = "lite"
entry = "bin/example"
`

func stageExample(t *testing.T, root string) (spec, stage string) {
	spec = filepath.Join(root, "gizlet.toml")
	writeFile(t, spec, []byte(testSpec), 0o644)
	writeFile(t, filepath.Join(root, "store/icon.png"), []byte("png"), 0o644)
	stage = filepath.Join(root, "stage")
	writeFile(t, filepath.Join(stage, "bin/example"), tinyELF(183, 0), 0o700)
	writeFile(t, filepath.Join(stage, "licenses/LICENSE"), []byte("text"), 0o600)
	return spec, stage
}

func TestPackIsReproducibleAndReadable(t *testing.T) {
	var packages [][]byte
	for range 2 {
		root := t.TempDir()
		spec, stage := stageExample(t, root)
		out, err := pack(spec, stage, root)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(out) != "io.gizlet.example-1.2.3-aarch64-unknown-linux-gnu-lite.gzl" {
			t.Errorf("package name %s", filepath.Base(out))
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		packages = append(packages, data)
	}
	if !bytes.Equal(packages[0], packages[1]) {
		t.Fatal("two packs of the same files differ")
	}
	zr, err := zip.NewReader(bytes.NewReader(packages[0]), int64(len(packages[0])))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	contents := map[string][]byte{}
	for _, f := range zr.File {
		names = append(names, f.Name)
		if f.Flags&0x8 != 0 || len(f.Extra) != 0 {
			t.Errorf("%s has a data descriptor or extra fields", f.Name)
		}
		wantMode := os.FileMode(0o644)
		if f.Name == "bin/example" {
			wantMode = 0o755
		}
		if f.Mode() != wantMode {
			t.Errorf("%s mode %s, want %s", f.Name, f.Mode(), wantMode)
		}
		rc, _ := f.Open()
		var buf bytes.Buffer
		buf.ReadFrom(rc)
		rc.Close()
		contents[f.Name] = buf.Bytes()
	}
	if got := strings.Join(names, " "); got != "bin/example icon.png licenses/LICENSE manifest.json CHECKSUMS" {
		t.Errorf("entries = %s", got)
	}
	wantManifest := `{
  "schema": 2,
  "kind": "service",
  "id": "io.gizlet.example",
  "name": "Example",
  "version": "1.2.3",
  "runtime": 1,
  "target": "aarch64-unknown-linux-gnu",
  "tier": "lite",
  "entry": "bin/example",
  "icon": "icon.png"
}
`
	if string(contents["manifest.json"]) != wantManifest {
		t.Errorf("manifest.json =\n%s", contents["manifest.json"])
	}
	if err := verifyChecksums(contents); err != nil {
		t.Error(err)
	}
	contents["licenses/LICENSE"] = []byte("changed")
	if err := verifyChecksums(contents); err == nil {
		t.Error("a changed file passed CHECKSUMS")
	}
	delete(contents, "licenses/LICENSE")
	if err := verifyChecksums(contents); err == nil {
		t.Error("a missing file passed CHECKSUMS")
	}
}

func TestPackRefusesBadEntries(t *testing.T) {
	for name, entry := range map[string][]byte{
		"x86-64":  tinyELF(62, 0),
		"dynamic": tinyELF(183, 3),
		"script":  []byte("#!/bin/sh\n"),
	} {
		root := t.TempDir()
		spec, stage := stageExample(t, root)
		writeFile(t, filepath.Join(stage, "bin/example"), entry, 0o755)
		if _, err := pack(spec, stage, root); err == nil {
			t.Errorf("%s entry accepted", name)
		}
	}
}

func TestLoadSpec(t *testing.T) {
	spec, err := loadSpec("../../gizlet.toml")
	if err != nil {
		t.Fatal(err)
	}
	if spec.ID != "io.github.idy.tailsplit" || spec.Kind != "service" || len(spec.Packages) != 1 || spec.Packages[0].Entry != "bin/tailsplit-service" || spec.Packages[0].Settings != "bin/tailsplit-settings" {
		t.Errorf("gizlet.toml: %+v", spec)
	}
	if len(spec.Subcategories) != 1 || spec.Subcategories[0] != "network" {
		t.Errorf("gizlet.toml subcategories: %v", spec.Subcategories)
	}
	withCapabilities := func(kind, list string) string {
		text := strings.Replace(testSpec, `entry = "bin/example"`, "entry = \"bin/example\"\ncapabilities = "+list, 1)
		return strings.Replace(text, `kind = "service"`, `kind = "`+kind+`"`, 1)
	}
	all := filepath.Join(t.TempDir(), "gizlet.toml")
	writeFile(t, all, []byte(withCapabilities("service", `["CAP_NET_ADMIN", "CAP_NET_BIND_SERVICE", "CAP_NET_RAW"]`)), 0o644)
	if spec, err := loadSpec(all); err != nil || len(spec.Packages[0].Capabilities) != 3 {
		t.Errorf("the three network capabilities were refused: %v", err)
	}
	for name, text := range map[string]string{
		"other capability": withCapabilities("service", `["CAP_SYS_ADMIN"]`),
		"lowercase":        withCapabilities("service", `["cap_net_admin"]`),
		"twice":            withCapabilities("service", `["CAP_NET_ADMIN", "CAP_NET_ADMIN"]`),
		"app capabilities": withCapabilities("app", `["CAP_NET_ADMIN"]`),
		"unknown key":      testSpec + "colour = \"#ffffff\"\n",
		"service category": strings.Replace(testSpec, `kind = "service"`, "kind = \"service\"\ncategory = \"app\"", 1),
		"bad kind":         strings.Replace(testSpec, `kind = "service"`, `kind = "daemon"`, 1),
		"bad id":           strings.Replace(testSpec, "io.gizlet.example", "Example", 1),
		"bad entry":        strings.Replace(testSpec, "bin/example", "../example", 1),
		"bad settings":     strings.Replace(testSpec, `entry = "bin/example"`, "entry = \"bin/example\"\nsettings = \"../settings\"", 1),
		"app settings":     strings.Replace(strings.Replace(testSpec, `kind = "service"`, `kind = "app"`, 1), `entry = "bin/example"`, "entry = \"bin/example\"\nsettings = \"bin/settings\"", 1),
	} {
		file := filepath.Join(t.TempDir(), "gizlet.toml")
		writeFile(t, file, []byte(text), 0o644)
		if _, err := loadSpec(file); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// The service creates a TUN interface and changes routes and policy rules,
// which a Gizlet OS that runs services as their own users allows only with
// CAP_NET_ADMIN declared in manifest.json.
func TestManifestDeclaresNetAdmin(t *testing.T) {
	spec, err := loadSpec("../../gizlet.toml")
	if err != nil {
		t.Fatal(err)
	}
	text, err := json.Marshal(spec.manifest(spec.Packages[0], "icon.png"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(text, &manifest); err != nil {
		t.Fatal(err)
	}
	if got, ok := manifest["capabilities"].([]any); !ok || len(got) != 1 || got[0] != "CAP_NET_ADMIN" {
		t.Errorf("manifest.json capabilities = %v, want [CAP_NET_ADMIN]", manifest["capabilities"])
	}

	// pack writes them into the package's manifest.json, after the entry.
	root := t.TempDir()
	specFile, stage := stageExample(t, root)
	declared := strings.Replace(testSpec, `entry = "bin/example"`, "entry = \"bin/example\"\ncapabilities = [\"CAP_NET_ADMIN\"]", 1)
	writeFile(t, specFile, []byte(declared), 0o644)
	out, err := pack(specFile, stage, root)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	rc, err := zr.Open("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.ReadFrom(rc)
	rc.Close()
	want := "  \"entry\": \"bin/example\",\n  \"capabilities\": [\n    \"CAP_NET_ADMIN\"\n  ],\n  \"icon\": \"icon.png\"\n"
	if !strings.Contains(buf.String(), want) {
		t.Errorf("manifest.json =\n%s", buf.String())
	}
}

func TestIdentify(t *testing.T) {
	if license, err := os.ReadFile("../../LICENSE"); err != nil || identify([][]byte{license}) != "GPL-3.0" {
		t.Errorf("this repository's GPL 3.0 text is %q (%v)", identify([][]byte{license}), err)
	}
	for text, want := range map[string]string{
		"Permission is hereby granted, free of charge, to any person":                                                                             "MIT",
		"Redistribution and use in source and binary forms ... Neither the name of Google":                                                        "BSD-3-Clause",
		"Redistribution and use in source and binary forms, with or without\nmodification":                                                        "BSD-2-Clause",
		"Apache License\n  Version 2.0, January 2004":                                                                                             "Apache-2.0",
		"it under the terms of the GNU General Public License as published by\nthe Free Software Foundation, either version 3 of the License, or": "GPL-3.0",
		"GNU GENERAL PUBLIC LICENSE\n   Version 3, 29 June 2007":                                                                                  "GPL-3.0",
		"Mozilla Public License Version 2.0 ... \"Secondary License\" means either the GNU General Public License, Version 2.0":                   "MPL-2.0",
		"GNU GENERAL PUBLIC LICENSE\n   Version 2, June 1991":                                                                                     "",
		"GNU AFFERO GENERAL PUBLIC LICENSE Version 3 ... either version 3 of the License":                                                         "",
		"GNU LESSER GENERAL PUBLIC LICENSE Version 2.1, February 1999":                                                                            "",
		"Permission to use, copy, modify, and/or distribute this software for any purpose":                                                        "ISC",
		"GNU GENERAL PUBLIC LICENSE Version 2. Permission is hereby granted, free of charge":                                                      "",
		"All rights reserved.": "",
		"SIL OPEN FONT LICENSE Version 1.1 ... Permission is hereby granted, free of charge, to any person obtaining a copy of the Font Software": "OFL-1.1",
	} {
		if got := identify([][]byte{[]byte(text)}); got != want {
			t.Errorf("identify(%.40q) = %q, want %q", text, got, want)
		}
	}
}

func TestLicenseNames(t *testing.T) {
	for name, want := range map[string]bool{
		"LICENSE": true, "LICENSE.txt": true, "COPYING": true, "NOTICE": true, "PATENTS": true,
		"LICENSE.libyaml": true, "license_test.go": false, "licenses.go": false, "README.md": false,
	} {
		if got := isLicenseFile(name); got != want {
			t.Errorf("isLicenseFile(%q) = %v", name, got)
		}
	}
	if got := escapeModulePath("github.com/Kodeworks/golang-image-ico"); got != "github.com/!kodeworks/golang-image-ico" {
		t.Errorf("escapeModulePath = %s", got)
	}
	if got := licenseDir("gopkg.in/yaml.v3", "v3.0.1"); got != "licenses/modules/gopkg.in/yaml.v3/v3.0.1" {
		t.Errorf("licenseDir = %s", got)
	}
}

const (
	mitText = "Permission is hereby granted, free of charge, to any person obtaining a copy\n"
	bsdText = "Redistribution and use in source and binary forms, with or without modification.\nNeither the name of the copyright holder nor the names\n"
)

func TestCollectLicensesIncludesBundledCode(t *testing.T) {
	root := t.TempDir()
	goroot := filepath.Join(root, "go")
	writeFile(t, filepath.Join(goroot, "VERSION"), []byte("go1.27.4\ntime 2026-11-01\n"), 0o644)
	writeFile(t, filepath.Join(goroot, "LICENSE"), []byte(bsdText), 0o644)
	writeFile(t, filepath.Join(goroot, "src/vendor/golang.org/x/net/LICENSE"), []byte("not collected"), 0o644)
	main := filepath.Join(root, "main")
	writeFile(t, filepath.Join(main, "LICENSE"), []byte(bsdText), 0o644)
	writeFile(t, filepath.Join(main, ".cache/dep/LICENSE"), []byte("not collected"), 0o644)
	modcache := filepath.Join(root, "mod")
	dep := filepath.Join(modcache, "example.com/!upper/dep@v1.2.3")
	writeFile(t, filepath.Join(dep, "LICENSE"), []byte(bsdText), 0o644)
	writeFile(t, filepath.Join(dep, "zstd/internal/xxhash/LICENSE.txt"), []byte(mitText), 0o644)
	writeFile(t, filepath.Join(dep, "zstd/internal/xxhash/xxhash.go"), []byte("package xxhash"), 0o644)
	writeFile(t, filepath.Join(dep, "testdata/LICENSE"), []byte("not collected"), 0o644)
	writeFile(t, filepath.Join(dep, "_examples/LICENSE"), []byte("not collected"), 0o644)
	writeFile(t, filepath.Join(dep, "vendor/x/LICENSE"), []byte("not collected"), 0o644)

	bi := &debug.BuildInfo{
		GoVersion: "go1.27.4",
		Main:      debug.Module{Path: "example.com/main", Version: "(devel)"},
		Deps:      []*debug.Module{{Path: "example.com/Upper/dep", Version: "v1.2.3"}},
	}
	stage := filepath.Join(root, "stage")
	list, err := collectLicenses(stage, map[string]*debug.BuildInfo{"prog": bi}, licenseSources{
		goroot: goroot, modcache: modcache, modules: map[string]string{"example.com/main": main},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, c := range list {
		files = append(files, c.Files...)
	}
	want := []string{
		"licenses/go/LICENSE",
		"licenses/modules/example.com/Upper/dep/v1.2.3/LICENSE",
		"licenses/modules/example.com/Upper/dep/v1.2.3/zstd/internal/xxhash/LICENSE.txt",
		"licenses/example.com/main/LICENSE",
	}
	if strings.Join(files, "\n") != strings.Join(want, "\n") {
		t.Errorf("collected\n%s\nwant\n%s", strings.Join(files, "\n"), strings.Join(want, "\n"))
	}
	if got := list[1].License; got != "MIT, BSD-3-Clause" {
		t.Errorf("dep terms = %q", got)
	}
	nested, err := os.ReadFile(filepath.Join(stage, "licenses/modules/example.com/Upper/dep/v1.2.3/zstd/internal/xxhash/LICENSE.txt"))
	if err != nil || string(nested) != mitText {
		t.Errorf("nested license = %q, %v", nested, err)
	}
	if _, err := os.Stat(filepath.Join(stage, "licenses/README.md")); err != nil {
		t.Error(err)
	}

	writeFile(t, filepath.Join(dep, "zstd/internal/xxhash/LICENSE.txt"), []byte("GNU General Public License"), 0o644)
	if _, err := collectLicenses(filepath.Join(root, "stage2"), map[string]*debug.BuildInfo{"prog": bi}, licenseSources{
		goroot: goroot, modcache: modcache, modules: map[string]string{"example.com/main": main},
	}, nil); err == nil {
		t.Error("bundled code under unreviewed terms was accepted")
	}
}

func TestCratesFollowNormalDependencies(t *testing.T) {
	dir := t.TempDir()
	registry := "registry+https://github.com/rust-lang/crates.io-index"
	for _, name := range []string{"linked", "deep", "builder", "tester"} {
		writeFile(t, filepath.Join(dir, name, "Cargo.toml"), []byte("[package]"), 0o644)
		writeFile(t, filepath.Join(dir, name, "LICENSE-MIT"), []byte(mitText), 0o644)
		writeFile(t, filepath.Join(dir, name, "tests", "LICENSE"), []byte("GNU General Public License"), 0o644)
	}
	meta := &cargoMetadata{}
	for _, name := range []string{"linked", "deep", "builder", "tester"} {
		meta.Packages = append(meta.Packages, struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Version      string `json:"version"`
			ManifestPath string `json:"manifest_path"`
			Source       *string
		}{ID: name, Name: name, Version: "1.0.0", ManifestPath: filepath.Join(dir, name, "Cargo.toml"), Source: &registry})
	}
	if err := json.Unmarshal([]byte(`{"root": "root", "nodes": [
		{"id": "root", "deps": [
			{"pkg": "linked", "dep_kinds": [{"kind": null}]},
			{"pkg": "builder", "dep_kinds": [{"kind": "build"}]},
			{"pkg": "tester", "dep_kinds": [{"kind": "dev"}]}]},
		{"id": "linked", "deps": [{"pkg": "deep", "dep_kinds": [{"kind": "build"}, {"kind": null}]}]}]}`), &meta.Resolve); err != nil {
		t.Fatal(err)
	}
	list, err := crates(meta, "settings")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range list {
		var files []string
		for name := range c.files {
			files = append(files, name)
		}
		got = append(got, c.Path+" "+c.Dir+" "+strings.Join(files, ","))
	}
	want := []string{"crates.io/linked licenses/crates/linked/1.0.0 LICENSE-MIT", "crates.io/deep licenses/crates/deep/1.0.0 LICENSE-MIT"}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("crates =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGizletDeviceInputCratePath(t *testing.T) {
	dir := t.TempDir()
	gitSrc := "git+https://github.com/gizlet/device-input?tag=v1.4.2#deadbeef"
	writeFile(t, filepath.Join(dir, "Cargo.toml"), []byte("[package]"), 0o644)
	writeFile(t, filepath.Join(dir, "LICENSE"), []byte(mitText), 0o644)
	meta := &cargoMetadata{}
	meta.Packages = append(meta.Packages, struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Version      string `json:"version"`
		ManifestPath string `json:"manifest_path"`
		Source       *string
	}{ID: "di", Name: "gizlet-device-input", Version: "1.4.2", ManifestPath: filepath.Join(dir, "Cargo.toml"), Source: &gitSrc})
	if err := json.Unmarshal([]byte(`{"root": "root", "nodes": [{"id": "root", "deps": [{"pkg": "di", "dep_kinds": [{"kind": null}]}]}]}`), &meta.Resolve); err != nil {
		t.Fatal(err)
	}
	list, err := crates(meta, "tailsplit-settings")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Path != "github.com/gizlet/device-input" {
		t.Fatalf("got %+v", list)
	}
	if err := copyNative(t.TempDir(), list); err != nil {
		t.Fatal(err)
	}
	if list[0].License != "MIT" {
		t.Errorf("license = %q, want MIT", list[0].License)
	}
}
