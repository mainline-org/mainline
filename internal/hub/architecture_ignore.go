package hub

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

// Apply the selected revision's Git rules even to tracked files. Stage
// only .gitignore files in a scratch repository, so current worktree,
// clone-local excludes, and global ignore rules cannot affect history.
func excludeIgnoredArchitectureFiles(files map[string]string, read func(string) ([]byte, error), ignoredPaths map[string]bool) error {
	var rules []string
	for filename := range files {
		if path.Base(filename) == ".gitignore" {
			rules = append(rules, filename)
		}
	}
	if len(rules) == 0 {
		return nil
	}
	dir, err := os.MkdirTemp("", "mainline-architecture-ignore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// Git can be invoked during a hook, where repository-local environment
	// overrides refer to the original repository.
	env := make([]string, 0, len(os.Environ()))
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") {
			env = append(env, value)
		}
	}
	init := exec.Command("git", "init", "--quiet", "--template=", dir)
	init.Env = env
	if output, err := init.CombinedOutput(); err != nil {
		return fmt.Errorf("prepare committed ignore rules: %w: %s", err, output)
	}
	for _, filename := range rules {
		rel := filepath.FromSlash(filename)
		if !filepath.IsLocal(rel) || path.Clean(filename) != filename {
			return fmt.Errorf("invalid Git ignore path %q", filename)
		}
		target := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		data, err := read(files[filename])
		if err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o600); err != nil {
			return err
		}
	}
	var stdin strings.Builder
	for filename := range files {
		stdin.WriteString(filename)
		stdin.WriteByte(0)
	}
	check := exec.Command("git", "-c", "core.excludesFile="+os.DevNull, "check-ignore", "--no-index", "--stdin", "-z")
	check.Dir, check.Env, check.Stdin = dir, env, strings.NewReader(stdin.String())
	output, err := check.Output()
	if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("evaluate committed ignore rules: %w", err)
	}
	for _, ignored := range strings.Split(string(output), "\x00") {
		if _, ok := files[ignored]; ok {
			ignoredPaths[ignored] = true
			delete(files, ignored)
		}
	}
	return nil
}
