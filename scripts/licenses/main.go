// Command licenses writes the licenses of everything that is linked into a release, for its archives and
// packages (§9 of the design). It fails if something has none, or a text that nobody has reviewed. Then it
// prints the lines that are missing in reviewed.txt: read the texts before you add them.
//
//	go run ./scripts/licenses > THIRD_PARTY_LICENSES.txt
package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"errors"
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
	"tinygo.org/x/espflasher/pkg/espflasher": {"esp-flasher-stub (in tinygo.org/x/espflasher)", "extra/LICENSE.esp-flasher-stub"},
}

type extra struct{ name, file string }

//go:embed extra
var extraTexts embed.FS

//go:embed reviewed.txt
var reviewedList string

var (
	textFile    = regexp.MustCompile(`(?i)^(licen[sc]es?|copying|unlicense|notice|copyright|patents)([-._].*)?$`)
	licenseFile = regexp.MustCompile(`(?i)^(licen[sc]es?|copying|unlicense)([-._].*)?$`)
)

type text struct{ path, content string }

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
			fmt.Fprintf(&page, "\n%s\n%s, %s\n\n%s\n", strings.Repeat("=", 80), name, filepath.Base(t.path), strings.TrimSpace(t.content))
		}
	}
	_, err = out.Write(page.Bytes())
	return err
}

// pkg is a linked package.
type pkg struct{ path, folder, component, module string } // module is the folder of its module

func collect() (map[string]component, error) {
	packages, err := linked()
	if err != nil {
		return nil, err
	}
	reviewed, err := parseReviewed(reviewedList)
	if err != nil {
		return nil, err
	}
	return gather(packages, reviewed)
}

// linked lists the packages of all platforms, and Go itself.
func linked() ([]pkg, error) {
	root, err := goCommand(nil, "env", "GOROOT", "GOVERSION")
	if err != nil {
		return nil, err
	}
	folder, version, _ := strings.Cut(strings.TrimSpace(root), "\n")
	packages := []pkg{{"", folder, "Go " + strings.TrimPrefix(version, "go"), folder}}
	for _, platform := range platforms {
		goos, goarch, _ := strings.Cut(platform, "/")
		list, err := goCommand([]string{"CGO_ENABLED=0", "GOOS=" + goos, "GOARCH=" + goarch}, "list", "-deps", "-f",
			"{{if not .Standard}}{{if not .Module.Main}}{{.ImportPath}}\t{{.Dir}}\t{{.Module.Path}} {{.Module.Version}}\t{{.Module.Dir}}{{end}}{{end}}",
			"./cmd/lumicore")
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(list) {
			if line = strings.TrimSpace(line); line == "" {
				continue // a package of ours or of Go
			}
			fields := strings.Split(line, "\t")
			if len(fields) != 4 {
				return nil, fmt.Errorf("go list: %q has not 4 fields", line)
			}
			packages = append(packages, pkg{fields[0], fields[1], fields[2], fields[3]})
		}
	}
	return packages, nil
}

// gather reads the texts of the packages and checks them.
func gather(packages []pkg, reviewed map[string]review) (map[string]component, error) {
	files := map[string]map[string]bool{} // paths, of each component
	texts := map[string][]text{}          // also of a component without any, for check
	for _, p := range packages {
		if files[p.component] == nil {
			files[p.component] = map[string]bool{}
			texts[p.component] = nil
		}
		if err := find(p.folder, p.module, files[p.component]); err != nil {
			return nil, err
		}
		if e, ok := extras[p.path]; ok {
			content, err := extraTexts.ReadFile(e.file)
			if err != nil {
				return nil, err
			}
			texts[e.name] = []text{{"scripts/licenses/" + e.file, string(content)}}
		}
	}
	for name, paths := range files {
		for _, path := range slices.Sorted(maps.Keys(paths)) {
			content, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			texts[name] = append(texts[name], text{path, string(content)})
		}
	}
	return check(texts, reviewed)
}

// check compares all texts with the reviewed ones.
func check(texts map[string][]text, reviewed map[string]review) (map[string]component, error) {
	components := map[string]component{}
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(texts)) {
		c := component{texts: texts[name]}
		licensed := false
		module, _, _ := strings.Cut(name, " ")
		for _, t := range c.texts {
			file := filepath.Base(t.path)
			print := fingerprint(t.content)
			known := reviewed[module+" "+file]
			if known.fingerprint != print {
				problems = append(problems, fmt.Sprintf("read %s, then add to scripts/licenses/reviewed.txt, or change there:\n  %s KIND %s %s",
					t.path, print, module, file))
			}
			if licenseFile.MatchString(file) {
				licensed = true
				if !slices.Contains(c.kinds, known.kind) {
					c.kinds = append(c.kinds, known.kind)
				}
			}
		}
		if !licensed {
			problems = append(problems, name+" has no file with a license")
		}
		components[name] = c
	}
	if problems != nil {
		return nil, errors.New(strings.Join(problems, "\n"))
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

// review is what somebody has found out about a text by reading it.
type review struct{ fingerprint, kind string }

// parseReviewed reads reviewed.txt: by "component file", without a version.
func parseReviewed(list string) (map[string]review, error) {
	found := map[string]review{}
	for line := range strings.Lines(list) {
		if line = strings.TrimSpace(line); line == "" || line[0] == '#' {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 4 {
			return nil, fmt.Errorf("reviewed.txt: %q has not 4 fields", line)
		}
		found[fields[2]+" "+fields[3]] = review{fields[0], fields[1]}
	}
	return found, nil
}

var (
	notice = regexp.MustCompile(`(?i)^copyright\b`)
	years  = regexp.MustCompile(`\b[0-9]{4}(\s*[-–,]\s*[0-9]{4})*\b`)
)

// fingerprint is that of the text without line breaks, and without the years in a line that starts with
// "Copyright". Everything else counts, also in that line.
func fingerprint(content string) string {
	var words []string
	for line := range strings.Lines(content) {
		if line = strings.TrimSpace(line); notice.MatchString(line) {
			line = years.ReplaceAllString(line, "YEARS")
		}
		words = append(words, strings.Fields(line)...)
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(words, " "))))[:32]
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
