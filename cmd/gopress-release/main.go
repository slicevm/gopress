package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var semverRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

type semver struct {
	Major int
	Minor int
	Patch int
	Pre   string
}

func parseSemver(s string) (semver, error) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return semver{}, fmt.Errorf("invalid SemVer %q (expected X.Y.Z or X.Y.Z-prerelease)", s)
	}
	maj, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	pat, _ := strconv.Atoi(m[3])
	return semver{Major: maj, Minor: min, Patch: pat, Pre: strings.TrimPrefix(m[4], "-")}, nil
}

func (v semver) String() string {
	base := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		return base + "-" + v.Pre
	}
	return base
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}
	root := findRepoRoot()
	sub := strings.ToLower(os.Args[1])

	switch sub {
	case "show":
		ver, err := readRootVersion(root)
		if err != nil {
			fatalf("read VERSION: %v", err)
		}
		commit := gitOut(root, "rev-parse", "--short", "HEAD")
		tags := gitOut(root, "tag", "--sort=-v:refname")
		latestTag := "(none)"
		if lines := strings.Split(strings.TrimSpace(tags), "\n"); len(lines) > 0 && lines[0] != "" {
			latestTag = lines[0]
		}
		fmt.Printf("GoPress Version:  %s (tag: v%s)\n", ver, ver)
		fmt.Printf("Git Commit:       %s\n", commit)
		fmt.Printf("Latest Git Tag:   %s\n", latestTag)
		if err := checkSync(root, ver); err != nil {
			fmt.Printf("Sync Status:      OUT OF SYNC (%v)\n", err)
			os.Exit(1)
		}
		fmt.Printf("Sync Status:      OK (VERSION, internal/version/version.go, web/admin/package.json)\n")

	case "check":
		ver, err := readRootVersion(root)
		if err != nil {
			fatalf("read VERSION: %v", err)
		}
		if err := checkSync(root, ver); err != nil {
			fatalf("version sync check failed: %v", err)
		}
		fmt.Printf("OK: all version files synced at %s (v%s)\n", ver, ver)

	case "bump":
		if len(os.Args) < 3 {
			fatalf("usage: gopress-release bump <patch|minor|major|X.Y.Z> [--commit] [--tag] [--no-changelog]")
		}
		target := strings.TrimSpace(os.Args[2])
		fs := flag.NewFlagSet("bump", flag.ExitOnError)
		doCommit := fs.Bool("commit", false, "Create a git release commit for the bumped version")
		doTag := fs.Bool("tag", false, "Create an annotated SemVer git tag vX.Y.Z (implies --commit if working tree changed)")
		noChangelog := fs.Bool("no-changelog", false, "Skip updating CHANGELOG.md")
		_ = fs.Parse(os.Args[3:])

		curStr, err := readRootVersion(root)
		if err != nil {
			fatalf("read VERSION: %v", err)
		}
		cur, err := parseSemver(curStr)
		if err != nil {
			fatalf("current VERSION: %v", err)
		}

		var next semver
		switch strings.ToLower(target) {
		case "patch":
			next = semver{Major: cur.Major, Minor: cur.Minor, Patch: cur.Patch + 1}
		case "minor":
			next = semver{Major: cur.Major, Minor: cur.Minor + 1, Patch: 0}
		case "major":
			next = semver{Major: cur.Major + 1, Minor: 0, Patch: 0}
		default:
			next, err = parseSemver(target)
			if err != nil {
				fatalf("%v", err)
			}
		}

		nextStr := next.String()
		if err := writeVersionFiles(root, nextStr); err != nil {
			fatalf("write version files: %v", err)
		}
		if !*noChangelog {
			if err := updateChangelog(root, nextStr); err != nil {
				fatalf("update CHANGELOG.md: %v", err)
			}
		}

		fmt.Printf("Bumped GoPress version: %s -> %s (tag v%s)\n", curStr, nextStr, nextStr)
		fmt.Println("Updated:")
		fmt.Println("  - VERSION")
		fmt.Println("  - internal/version/version.go")
		fmt.Println("  - web/admin/package.json")
		if !*noChangelog {
			fmt.Println("  - CHANGELOG.md")
		}

		if *doCommit || *doTag {
			files := []string{"VERSION", "internal/version/version.go", "web/admin/package.json"}
			if !*noChangelog {
				files = append(files, "CHANGELOG.md")
			}
			runGit(root, append([]string{"add"}, files...)...)
			runGit(root, "commit", "-m", fmt.Sprintf("chore(release): v%s", nextStr))
			fmt.Printf("Created git commit: chore(release): v%s\n", nextStr)
		}
		if *doTag {
			tag := "v" + nextStr
			runGit(root, "tag", "-a", tag, "-m", fmt.Sprintf("GoPress %s", tag))
			fmt.Printf("Created annotated git tag: %s\n", tag)
			fmt.Printf("\nPublish to GitHub:\n  git push origin main %s\n", tag)
		} else {
			fmt.Printf("\nNext steps to cut GitHub release v%s:\n", nextStr)
			fmt.Printf("  1. Review CHANGELOG.md & verify matching GitHub Milestone `v%s`\n", nextStr)
			fmt.Printf("  2. git add VERSION internal/version/version.go web/admin/package.json CHANGELOG.md\n")
			fmt.Printf("  3. git commit -m \"chore(release): v%s\"\n", nextStr)
			fmt.Printf("  4. git tag -a v%s -m \"GoPress v%s\"\n", nextStr, nextStr)
			fmt.Printf("  5. git push origin main v%s   # triggers .github/workflows/release.yml\n", nextStr)
		}

	default:
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println("GoPress Central Version & Release CLI")
	fmt.Println("")
	fmt.Println("Usage:")
	fmt.Println("  go run ./cmd/gopress-release show")
	fmt.Println("  go run ./cmd/gopress-release check")
	fmt.Println("  go run ./cmd/gopress-release bump <patch|minor|major|X.Y.Z> [--commit] [--tag] [--no-changelog]")
}

func findRepoRoot() string {
	wd, _ := os.Getwd()
	dir := wd
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return wd
}

func readRootVersion(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func checkSync(root, expected string) error {
	goSrc, err := os.ReadFile(filepath.Join(root, "internal", "version", "version.go"))
	if err != nil {
		return err
	}
	goRe := regexp.MustCompile(`(?m)^\s*Version\s*=\s*"([^"]+)"`)
	m := goRe.FindSubmatch(goSrc)
	if m == nil || string(m[1]) != expected {
		got := ""
		if m != nil {
			got = string(m[1])
		}
		return fmt.Errorf("internal/version/version.go has %q, expected %q", got, expected)
	}

	pkgRaw, err := os.ReadFile(filepath.Join(root, "web", "admin", "package.json"))
	if err != nil {
		return err
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(pkgRaw, &pkg); err != nil {
		return err
	}
	if pkg.Version != expected {
		return fmt.Errorf("web/admin/package.json has %q, expected %q", pkg.Version, expected)
	}
	return nil
}

func writeVersionFiles(root, nextVer string) error {
	// 1. Root VERSION
	if err := os.WriteFile(filepath.Join(root, "VERSION"), []byte(nextVer+"\n"), 0o644); err != nil {
		return err
	}

	// 2. internal/version/version.go
	goPath := filepath.Join(root, "internal", "version", "version.go")
	goRaw, err := os.ReadFile(goPath)
	if err != nil {
		return err
	}
	goRe := regexp.MustCompile(`(?m)^(\s*Version\s*=\s*)"[^"]+"`)
	if !goRe.Match(goRaw) {
		return fmt.Errorf("could not locate Version constant in %s", goPath)
	}
	goUpdated := goRe.ReplaceAll(goRaw, []byte(fmt.Sprintf(`${1}"%s"`, nextVer)))
	if err := os.WriteFile(goPath, goUpdated, 0o644); err != nil {
		return err
	}

	// 3. web/admin/package.json (preserve formatting cleanly with targeted regex replacement)
	pkgPath := filepath.Join(root, "web", "admin", "package.json")
	pkgRaw, err := os.ReadFile(pkgPath)
	if err != nil {
		return err
	}
	pkgRe := regexp.MustCompile(`(?m)^(\s*"version"\s*:\s*)"[^"]+"`)
	if !pkgRe.Match(pkgRaw) {
		return fmt.Errorf("could not locate version field in %s", pkgPath)
	}
	pkgUpdated := pkgRe.ReplaceAll(pkgRaw, []byte(fmt.Sprintf(`${1}"%s"`, nextVer)))
	return os.WriteFile(pkgPath, pkgUpdated, 0o644)
}

func updateChangelog(root, nextVer string) error {
	chPath := filepath.Join(root, "CHANGELOG.md")
	today := time.Now().UTC().Format("2006-01-02")
	header := fmt.Sprintf("## [v%s] - %s", nextVer, today)

	raw, err := os.ReadFile(chPath)
	if err != nil {
		if os.IsNotExist(err) {
			content := fmt.Sprintf("# Changelog\n\nAll notable changes to GoPress are documented in this file.\nReleases follow [Semantic Versioning](https://semver.org/) and are tagged (`vX.Y.Z`) with matching GitHub Milestones.\n\n## [Unreleased]\n\n%s\n\n- Release `v%s`.\n", header, nextVer)
			return os.WriteFile(chPath, []byte(content), 0o644)
		}
		return err
	}
	src := string(raw)
	if strings.Contains(src, fmt.Sprintf("## [v%s]", nextVer)) {
		return nil
	}
	const marker = "## [Unreleased]"
	if idx := strings.Index(src, marker); idx >= 0 {
		insertAt := idx + len(marker)
		updated := src[:insertAt] + "\n\n" + header + src[insertAt:]
		return os.WriteFile(chPath, []byte(updated), 0o644)
	}
	updated := marker + "\n\n" + header + "\n\n" + src
	return os.WriteFile(chPath, []byte(updated), 0o644)
}

func gitOut(dir string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func runGit(dir string, args ...string) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fatalf("git %s failed: %v", strings.Join(args, " "), err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", args...)
	os.Exit(1)
}
