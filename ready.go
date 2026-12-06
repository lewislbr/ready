package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

type (
	task struct {
		Command   string `yaml:"command"`
		Directory string `yaml:"directory"`
		Name      string `yaml:"name"`
	}
	config struct {
		// Pointers preserve null entries so validation can reject them.
		Tasks []*task `yaml:"tasks"`
	}
)

var Version string

func main() {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		fmt.Println("\n\nReady stopped 🛑")
		os.Exit(1)
	}()

	if len(os.Args) > 1 && os.Args[1] == "init" {
		err := installHook()
		if err != nil {
			log.Fatalf("Error installing hook: %v 💥\n", err)
		}
		fmt.Println("Ready ready ✅")
		os.Exit(0)
	}

	all := flag.Bool("all", false, "Run all tasks without commit")
	version := flag.Bool("version", false, "Print Ready version")

	flag.Parse()

	if *version {
		if Version == "" {
			info, ok := debug.ReadBuildInfo()
			if !ok {
				log.Fatal("Failed to read build info 💥\n")
			}
			fmt.Printf("Ready version %v ℹ️\n", info.Main.Version)
			return
		}
		fmt.Printf("Ready version %v ℹ️\n", Version)
		return
	}

	cfg, err := newConfig().withYAML()
	if err != nil {
		log.Fatalf("Failed to get config: %v 💥\n", err)
	}

	completed := 0
	start := time.Now()

	for _, t := range cfg.Tasks {
		if !*all {
			cmd := exec.Command("git", "diff", "--name-only", "--cached", "--no-renames", "-z")
			cmd.Stderr = os.Stderr
			staged, err := cmd.Output()
			if err != nil {
				log.Fatalf("Error determining files with changes: %v 💥\n", err)
			}
			if !hasStagedFiles(staged, t.Directory) {
				continue
			}
		}
		fmt.Printf("Running task %s... ⏳ ", t.Name)
		output, err := runTask(*t)
		if err != nil {
			fmt.Printf("Failure ❌\n\n%v\n", err)
			os.Exit(1)
			break
		}
		completed++
		if output == "" {
			fmt.Printf("Success ✅\n\n")
		} else {
			fmt.Printf("Success ✅\n\n%v\n", output)
		}
	}

	if completed == 0 {
		fmt.Println("Nothing to do 💤")
		return
	}

	fmt.Printf("%d tasks completed successfully in %v ✨\n\n", completed, time.Since(start).Round(time.Millisecond))
}

func installHook() error {
	cmd := exec.Command("git", "rev-parse", "--git-path", "hooks/pre-commit")
	cmd.Stderr = os.Stderr
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("determining hook path: %w", err)
	}
	hook := filepath.FromSlash(strings.TrimSuffix(string(output), "\n"))
	_, err = os.Stat(hook)
	if err == nil {
		fmt.Printf("A pre-commit hook already exists at %q ℹ️  Do you want to overwrite it? [yes/no]\n", hook)
		res := ""
		fmt.Fscan(os.Stdin, &res)
		if res != "yes" {
			fmt.Println("Ready stopped 🛑")
			os.Exit(0)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking hook: %w", err)
	}

	content := []byte(`#!/bin/sh
# Hook created by Ready https://github.com/lewislbr/ready

initial_state=$(git diff --binary --no-ext-diff --no-textconv) || exit $?

ready || exit $?

latest_state=$(git diff --binary --no-ext-diff --no-textconv) || exit $?
if [ "$latest_state" != "$initial_state" ]; then
	echo "Some files have been modified by the hook. Please handle them and commit again 🔧"
	exit 1
fi

exit 0
`)
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		return fmt.Errorf("creating hooks directory: %w", err)
	}
	err = os.WriteFile(hook, content, 0o755)
	if err != nil {
		return fmt.Errorf("creating file: %w", err)
	}
	if err := os.Chmod(hook, 0o755); err != nil {
		return fmt.Errorf("making hook executable: %w", err)
	}

	return nil
}

func newConfig() *config {
	return &config{}
}

func (c *config) withYAML() (*config, error) {
	path, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("determining current path: %w", err)
	}

	file := filepath.Join(strings.TrimSuffix(string(path), "\n"), "ready.yaml")
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("reading file: %w", err)
	}

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	err = decoder.Decode(c)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("unmarshalling data: %w", err)
	}
	if err := c.validate(); err != nil {
		return nil, err
	}

	return c, nil
}

func (c *config) validate() error {
	if c.Tasks == nil {
		return errors.New("tasks is required")
	}
	for i, t := range c.Tasks {
		if t == nil || strings.TrimSpace(t.Name) == "" {
			return fmt.Errorf("task %d: name is required", i+1)
		}
		if strings.TrimSpace(t.Command) == "" {
			return fmt.Errorf("task %d (%q): command is required", i+1, t.Name)
		}
	}
	return nil
}

func runTask(t task) (string, error) {
	var cmd *exec.Cmd

	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", t.Command)
	} else {
		cmd = exec.Command("/bin/sh", "-c", t.Command)
	}

	if t.Directory != "" {
		cmd.Dir = t.Directory
	}

	output, err := cmd.CombinedOutput()
	if err != nil {
		if string(output) == "" {
			return "", err
		}
		return "", errors.New(string(output))
	}

	return string(output), nil
}

func hasStagedFiles(staged []byte, dir string) bool {
	if len(staged) == 0 {
		return false
	}
	dir = filepath.ToSlash(filepath.Clean(dir))
	if dir == "." {
		return true
	}
	for file := range strings.SplitSeq(string(staged), "\x00") {
		if strings.HasPrefix(file, dir+"/") {
			return true
		}
	}
	return false
}
