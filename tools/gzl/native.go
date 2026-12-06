package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
)

// nativeSources are the parts of the settings program that are not Go
// modules: the Rust crates it links, read from `cargo metadata`, Rust's
// standard library, the compiler-rt and libunwind that zig links in, and the
// fonts it ships.
type nativeSources struct {
	// The program's name in the index.
	program string
	// `cargo metadata --format-version 1 --filter-platform TARGET` of its crate.
	metadata string
	// The Rust toolchain's version and its share/doc/rust folder.
	rustVersion string
	rustDocs    string
	// The zig installation that linked it, and its version.
	zig        string
	zigVersion string
}

type cargoMetadata struct {
	Packages []struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Version      string `json:"version"`
		ManifestPath string `json:"manifest_path"`
		Source       *string
	} `json:"packages"`
	Resolve struct {
		Root  string `json:"root"`
		Nodes []struct {
			ID   string `json:"id"`
			Deps []struct {
				Pkg      string `json:"pkg"`
				DepKinds []struct {
					Kind *string `json:"kind"`
				} `json:"dep_kinds"`
			} `json:"deps"`
		} `json:"nodes"`
	} `json:"resolve"`
}

// nativeComponent is a component with the files to copy for it: package name -> source path.
type nativeComponent struct {
	*Component
	files map[string]string
}

// crates lists the crates the program links: those the root reaches through
// normal dependencies, leaving out build scripts, procedural macros and tests.
func crates(meta *cargoMetadata, program string) ([]nativeComponent, error) {
	deps := map[string][]string{}
	for _, n := range meta.Resolve.Nodes {
		for _, d := range n.Deps {
			for _, k := range d.DepKinds {
				if k.Kind == nil {
					deps[n.ID] = append(deps[n.ID], d.Pkg)
					break
				}
			}
		}
	}
	linked := map[string]bool{}
	queue := []string{meta.Resolve.Root}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, d := range deps[id] {
			if !linked[d] {
				linked[d] = true
				queue = append(queue, d)
			}
		}
	}
	var list []nativeComponent
	for _, p := range meta.Packages {
		if !linked[p.ID] || p.ID == meta.Resolve.Root {
			continue
		}
		if p.Source == nil {
			return nil, fmt.Errorf("the crate %s is a local folder, not from crates.io", p.Name)
		}
		dir := filepath.Dir(p.ManifestPath)
		names, err := moduleLicenseFiles(dir, true)
		if err != nil {
			return nil, fmt.Errorf("%s@%s: %w", p.Name, p.Version, err)
		}
		c := nativeComponent{&Component{Path: "crates.io/" + p.Name, Version: p.Version, Dir: "licenses/crates/" + portablePath(p.Name) + "/" + p.Version, UsedBy: []string{program}}, map[string]string{}}
		for _, n := range names {
			c.files[portablePath(n)] = filepath.Join(dir, filepath.FromSlash(n))
		}
		if p.Name == "raylib-sys" && p.Version == "6.0.0" {
			c.files["LICENSE.md"] = "packaging/licenses/raylib-sys-6.0.0.md"
			c.files["raylib-LICENSE"] = filepath.Join(dir, "raylib", "LICENSE")
		}
		if p.Name == "gizlet-device-input" {
			c.Path = "github.com/gizlet/device-input"
		}
		if p.Name == "rayui" {
			c.Path = "github.com/gizlet/rayui"
			for _, item := range [][2]string{{"Inter", "Inter-OFL.txt"}, {"SpaceGrotesk", "SpaceGrotesk-OFL.txt"}, {"DroidSansFallback", "DroidSansFallback-LICENSE.txt"}} {
				font, license := item[0], item[1]
				list = append(list, nativeComponent{
					&Component{Path: "font " + font, Dir: "licenses/fonts/" + font, UsedBy: []string{program}},
					map[string]string{"LICENSE.txt": filepath.Join(dir, "fonts", license)},
				})
			}
		}
		list = append(list, c)
	}
	if meta.Resolve.Root == "" || len(list) == 0 {
		return nil, fmt.Errorf("cargo metadata names no crates the program links")
	}
	return list, nil
}

func (s nativeSources) components() ([]nativeComponent, error) {
	data, err := os.ReadFile(s.metadata)
	if err != nil {
		return nil, err
	}
	var meta cargoMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("%s: %w", s.metadata, err)
	}
	list, err := crates(&meta, s.program)
	if err != nil {
		return nil, err
	}
	fixed := func(p, version, dir string, files map[string]string) nativeComponent {
		return nativeComponent{&Component{Path: p, Version: version, Dir: dir, UsedBy: []string{s.program}}, files}
	}
	list = append(list,
		// Rust's standard library is MIT OR Apache-2.0; COPYRIGHT-library lists what it bundles.
		fixed("Rust standard library", s.rustVersion, "licenses/rust", map[string]string{
			"LICENSE-MIT.txt":        filepath.Join(s.rustDocs, "licenses", "MIT.txt"),
			"LICENSE-APACHE.txt":     filepath.Join(s.rustDocs, "licenses", "Apache-2.0.txt"),
			"COPYRIGHT-library.html": filepath.Join(s.rustDocs, "COPYRIGHT-library.html"),
		}),
		fixed("zig compiler-rt", s.zigVersion, "licenses/zig", map[string]string{"LICENSE": filepath.Join(s.zig, "LICENSE")}),
		fixed("LLVM libunwind (from zig)", s.zigVersion, "licenses/zig/libunwind", map[string]string{"LICENSE.TXT": filepath.Join(s.zig, "lib", "libunwind", "LICENSE.TXT")}),
	)
	return list, nil
}

// copyNative copies each native component's files into the stage and names its license.
func copyNative(stage string, list []nativeComponent) error {
	var missing, unknown []string
	for _, c := range list {
		names := make([]string, 0, len(c.files))
		for n := range c.files {
			names = append(names, n)
		}
		sort.Strings(names)
		var texts [][]byte
		for _, n := range names {
			data, err := os.ReadFile(c.files[n])
			if err != nil {
				return fmt.Errorf("%s: %w", c.Path, err)
			}
			name := path.Join(c.Dir, n)
			dest := filepath.Join(stage, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(dest, data, 0o644); err != nil {
				return err
			}
			c.Files = append(c.Files, name)
			if isLicenseFile(n) {
				texts = append(texts, data)
			}
		}
		if len(texts) == 0 {
			missing = append(missing, c.Path)
			continue
		}
		if c.License = identify(texts); c.License == "" {
			unknown = append(unknown, c.Path)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("no license file found for %v", missing)
	}
	if len(unknown) > 0 {
		return fmt.Errorf("unrecognized license terms for %v; review them before shipping", unknown)
	}
	return nil
}
