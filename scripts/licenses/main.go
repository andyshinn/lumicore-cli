// Command licenses writes the licenses of everything that is linked into a release, for its archives and
// packages (§9 of the design). It fails if something has none, or one that it does not know.
//
//	go run ./scripts/licenses > THIRD_PARTY_LICENSES.txt
package main

import (
	"bufio"
	"bytes"
	"embed"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Of a release, see .goreleaser.yaml. What is linked depends on the platform.
var platforms = []string{"darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64", "linux/arm", "windows/amd64"}

// extras are for what is inside of a package without its license, by the path of the package.
var extras = map[string]extra{
	"tinygo.org/x/espflasher/pkg/espflasher": {"esp-flasher-stub (in tinygo.org/x/espflasher)", "extra/esp-flasher-stub.txt"},
}

type extra struct{ name, file string }

//go:embed extra
var extraTexts embed.FS

var (
	textFile    = regexp.MustCompile(`(?i)^(licen[sc]es?|copying|unlicense|notice|copyright|patents)([-._].*)?$`)
	licenseFile = regexp.MustCompile(`(?i)^(licen[sc]es?|copying|unlicense)([-._].*)?$`)
)

type text struct{ file, content string }

type component struct {
	kinds []string
	texts []text
}

func main() {
	if err := run(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "licenses:", err)
		os.Exit(1)
	}
}

func run(out io.Writer) error {
	components, err := collect()
	if err != nil {
		return err
	}
	names := slices.Sorted(maps.Keys(components))
	var page bytes.Buffer
	page.WriteString("lumicore contains these components. Their licenses follow.\n\n")
	for _, name := range names {
		fmt.Fprintf(&page, "  %s: %s\n", name, strings.Join(components[name].kinds, ", "))
	}
	for _, name := range names {
		for _, t := range components[name].texts {
			fmt.Fprintf(&page, "\n%s\n%s, %s\n\n%s\n", strings.Repeat("=", 80), name, t.file, strings.TrimSpace(t.content))
		}
	}
	_, err = out.Write(page.Bytes())
	return err
}

func collect() (map[string]component, error) {
	root, err := goCommand(nil, "env", "GOROOT", "GOVERSION")
	if err != nil {
		return nil, err
	}
	folder, version, _ := strings.Cut(strings.TrimSpace(root), "\n")
	files := map[string]map[string]bool{} // of each component
	add := func(name, from, to string) error {
		if files[name] == nil {
			files[name] = map[string]bool{}
		}
		return find(from, to, files[name])
	}
	if err := add("Go "+strings.TrimPrefix(strings.TrimSpace(version), "go"), folder, folder); err != nil {
		return nil, err
	}
	components := map[string]component{}
	for _, platform := range platforms {
		goos, goarch, _ := strings.Cut(platform, "/")
		list, err := goCommand([]string{"CGO_ENABLED=0", "GOOS=" + goos, "GOARCH=" + goarch}, "list", "-deps", "-f",
			"{{if not .Standard}}{{if not .Module.Main}}{{.ImportPath}}\t{{.Dir}}\t{{.Module.Path}} {{.Module.Version}}\t{{.Module.Dir}}{{end}}{{end}}",
			"./cmd/lumicore")
		if err != nil {
			return nil, err
		}
		for lines := bufio.NewScanner(strings.NewReader(list)); lines.Scan(); {
			fields := strings.Split(lines.Text(), "\t")
			if len(fields) != 4 {
				continue // an empty line, for a package of ours or of Go
			}
			if err := add(fields[2], fields[1], fields[3]); err != nil {
				return nil, err
			}
			if e, ok := extras[fields[0]]; ok {
				content, err := extraTexts.ReadFile(e.file)
				if err != nil {
					return nil, err
				}
				components[e.name] = component{[]string{kind(string(content))}, []text{{filepath.Base(e.file), string(content)}}}
			}
		}
	}
	for name, paths := range files {
		c, err := read(paths)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		components[name] = c
	}
	return components, nil
}

// find adds the files with licenses in the folder of a package and above it, up to that of its module.
func find(from, to string, found map[string]bool) error {
	for folder := from; ; folder = filepath.Dir(folder) {
		entries, err := os.ReadDir(folder)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.IsDir() && filepath.Ext(entry.Name()) != ".go" && textFile.MatchString(entry.Name()) {
				found[filepath.Join(folder, entry.Name())] = true
			}
		}
		if folder == to || folder == filepath.Dir(folder) {
			return nil
		}
	}
}

func read(paths map[string]bool) (component, error) {
	var c component
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		content, err := os.ReadFile(path)
		if err != nil {
			return c, err
		}
		name := filepath.Base(path)
		if licenseFile.MatchString(name) {
			k := kind(string(content))
			if k == "" {
				return c, fmt.Errorf("the license in %s is not known. Read it, and add it to scripts/licenses if it fits to ours", path)
			}
			if !slices.Contains(c.kinds, k) {
				c.kinds = append(c.kinds, k)
			}
		}
		c.texts = append(c.texts, text{name, string(content)})
	}
	if len(c.kinds) == 0 {
		return c, fmt.Errorf("has no file with a license")
	}
	return c, nil
}

// kind recognizes the licenses that may be linked: those that only want their text to be passed on.
func kind(content string) string {
	words := strings.Join(strings.Fields(content), " ")
	switch {
	case strings.Contains(words, "GNU GENERAL PUBLIC") || strings.Contains(words, "GNU LESSER") || strings.Contains(words, "Mozilla Public"):
		return ""
	case strings.Contains(words, "Permission is hereby granted, free of charge, to any person obtaining a copy"):
		return "MIT"
	case strings.Contains(words, "Apache License Version 2.0"):
		return "Apache-2.0"
	case strings.Contains(words, "Redistribution and use in source and binary forms, with or without modification, are permitted"):
		if strings.Contains(strings.ToLower(words), "neither the name") {
			return "BSD-3-Clause"
		}
		return "BSD-2-Clause"
	}
	return ""
}

func goCommand(env []string, args ...string) (string, error) {
	command := exec.Command("go", args...)
	command.Env = append(os.Environ(), env...)
	command.Stderr = os.Stderr
	out, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w", args[0], err)
	}
	return string(out), nil
}
