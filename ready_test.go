package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestHookSafety(t *testing.T) {
	binary := buildReady(t)
	env := readyTestEnv(binary)

	for _, tt := range []struct {
		name        string
		unstaged    []byte
		command     string
		wantCommit  bool
		wantMessage string
	}{
		{
			name:       "unchanged files",
			command:    "echo checked",
			wantCommit: true,
		},
		{
			name:       "unchanged existing unstaged changes",
			unstaged:   []byte("before\n"),
			command:    "echo checked",
			wantCommit: true,
		},
		{
			name:        "new unstaged changes",
			command:     "echo after> tracked.txt",
			wantMessage: "Some files have been modified by the hook",
		},
		{
			name:        "modified existing unstaged text",
			unstaged:    []byte("before\n"),
			command:     "echo after> tracked.txt",
			wantMessage: "Some files have been modified by the hook",
		},
		{
			name:        "modified existing unstaged binary",
			unstaged:    []byte{0, 1},
			command:     "git show HEAD:replacement.bin > tracked.txt",
			wantMessage: "Some files have been modified by the hook",
		},
		{
			name:        "failed task",
			command:     "exit 7",
			wantMessage: "Failure",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			runTestCommand(t, dir, env, "git", "init", "-q")
			runTestCommand(t, dir, env, "git", "config", "user.name", "Ready Test")
			runTestCommand(t, dir, env, "git", "config", "user.email", "ready@example.invalid")
			runTestCommand(t, dir, env, "git", "config", "core.autocrlf", "false")
			writeTestFile(t, filepath.Join(dir, "tracked.txt"), []byte("committed\n"))
			writeTestFile(t, filepath.Join(dir, "replacement.bin"), []byte{0, 2})
			runTestCommand(t, dir, env, "git", "add", ".")
			runTestCommand(t, dir, env, "git", "commit", "-qm", "initial")
			initialHead := runTestCommand(t, dir, env, "git", "rev-parse", "HEAD")

			writeTestFile(t, filepath.Join(dir, "tracked.txt"), []byte("staged\n"))
			runTestCommand(t, dir, env, "git", "add", "tracked.txt")
			if tt.unstaged != nil {
				writeTestFile(t, filepath.Join(dir, "tracked.txt"), tt.unstaged)
			}
			writeTestFile(t, filepath.Join(dir, "ready.yaml"), []byte("tasks:\n  - name: check\n    command: "+tt.command+"\n"))
			runTestCommand(t, dir, env, binary, "init")

			cmd := exec.Command("git", "commit", "-qm", "checked")
			cmd.Dir = dir
			cmd.Env = env
			output, err := cmd.CombinedOutput()
			if (err == nil) != tt.wantCommit {
				t.Fatalf("commit error = %v, want commit = %v\n%s", err, tt.wantCommit, output)
			}
			if !strings.Contains(string(output), tt.wantMessage) {
				t.Errorf("commit output does not contain %q:\n%s", tt.wantMessage, output)
			}
			head := runTestCommand(t, dir, env, "git", "rev-parse", "HEAD")
			if committed := head != initialHead; committed != tt.wantCommit {
				t.Errorf("commit changed HEAD = %v, want %v", committed, tt.wantCommit)
			}
			if staged := runTestCommand(t, dir, env, "git", "show", ":tracked.txt"); staged != "staged\n" {
				t.Errorf("staged content changed to %q", staged)
			}
		})
	}
}

func TestHookInstallation(t *testing.T) {
	binary := buildReady(t)
	env := readyTestEnv(binary)

	for _, tt := range []struct {
		name       string
		worktree   bool
		hooksPath  string
		nested     bool
		gitWarning bool
	}{
		{name: "regular repository"},
		{name: "repository subdirectory", nested: true},
		{name: "linked worktree", worktree: true},
		{name: "relative hooks path", hooksPath: "relative"},
		{name: "relative hooks path from subdirectory", hooksPath: "relative", nested: true},
		{name: "absolute hooks path", hooksPath: "absolute"},
		{name: "linked worktree with relative hooks path", worktree: true, hooksPath: "relative", nested: true},
		{name: "linked worktree with absolute hooks path", worktree: true, hooksPath: "absolute"},
		{name: "Git warning", gitWarning: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			runTestCommand(t, dir, env, "git", "init", "-q", "--template=")
			runTestCommand(t, dir, env, "git", "config", "user.name", "Ready Test")
			runTestCommand(t, dir, env, "git", "config", "user.email", "ready@example.invalid")
			writeTestFile(t, filepath.Join(dir, "tracked.txt"), []byte("original\n"))
			runTestCommand(t, dir, env, "git", "add", ".")
			runTestCommand(t, dir, env, "git", "commit", "-qm", "initial")
			hook := filepath.Join(dir, ".git", "hooks", "pre-commit")
			if tt.worktree {
				worktree := filepath.Join(t.TempDir(), "linked worktree")
				runTestCommand(t, dir, env, "git", "worktree", "add", "-qb", "linked", worktree)
				dir = worktree
			}
			switch tt.hooksPath {
			case "relative":
				runTestCommand(t, dir, env, "git", "config", "core.hooksPath", "custom hooks")
				hook = filepath.Join(dir, "custom hooks", "pre-commit")
			case "absolute":
				hooksDir := filepath.Join(t.TempDir(), "shared hooks")
				runTestCommand(t, dir, env, "git", "config", "core.hooksPath", hooksDir)
				hook = filepath.Join(hooksDir, "pre-commit")
			}
			if tt.gitWarning {
				runTestCommand(t, dir, env, "git", "config", "core.fsyncObjectFiles", "true")
			}
			cwd := dir
			if tt.nested {
				cwd = filepath.Join(dir, "nested")
				if err := os.Mkdir(cwd, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			runTestCommand(t, cwd, env, binary, "init")
			content, err := os.ReadFile(hook)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(content), "#!/bin/sh\n") {
				t.Errorf("hook does not start with the shell shebang:\n%s", content)
			}

			writeTestFile(t, filepath.Join(dir, "ready.yaml"), []byte("tasks:\n  - name: check\n    command: exit 7\n"))
			writeTestFile(t, filepath.Join(dir, "tracked.txt"), []byte("changed\n"))
			runTestCommand(t, dir, env, "git", "add", "tracked.txt")
			initialHead := runTestCommand(t, dir, env, "git", "rev-parse", "HEAD")
			cmd := exec.Command("git", "commit", "-qm", "checked")
			cmd.Dir = dir
			cmd.Env = env
			output, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("commit succeeded despite the failing task:\n%s", output)
			}
			if !strings.Contains(string(output), "Running task check...") || !strings.Contains(string(output), "Failure") {
				t.Errorf("Git did not run the installed hook:\n%s", output)
			}
			if head := runTestCommand(t, dir, env, "git", "rev-parse", "HEAD"); head != initialHead {
				t.Error("failed hook allowed a commit")
			}
		})
	}
}

func TestHookOverwrite(t *testing.T) {
	binary := buildReady(t)
	env := readyTestEnv(binary)
	const original = "#!/bin/sh\nexit 0\n"

	for _, tt := range []struct {
		name          string
		hooksPath     string
		input         string
		wantOverwrite bool
	}{
		{name: "overwrite", input: "yes\n", wantOverwrite: true},
		{name: "decline", input: "no\n"},
		{name: "EOF"},
		{name: "overwrite configured hook", hooksPath: "custom hooks", input: "yes\n", wantOverwrite: true},
		{name: "decline configured hook", hooksPath: "custom hooks", input: "no\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			runTestCommand(t, dir, env, "git", "init", "-q", "--template=")
			hooksDir := filepath.Join(dir, ".git", "hooks")
			if tt.hooksPath != "" {
				runTestCommand(t, dir, env, "git", "config", "core.hooksPath", tt.hooksPath)
				hooksDir = filepath.Join(dir, tt.hooksPath)
			}
			if err := os.MkdirAll(hooksDir, 0o755); err != nil {
				t.Fatal(err)
			}
			hook := filepath.Join(hooksDir, "pre-commit")
			writeTestFile(t, hook, []byte(original))
			cmd := exec.Command(binary, "init")
			cmd.Dir = dir
			cmd.Env = env
			cmd.Stdin = strings.NewReader(tt.input)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("init failed: %v\n%s", err, output)
			}
			if !strings.Contains(string(output), "A pre-commit hook already exists") {
				t.Errorf("missing overwrite prompt:\n%s", output)
			}
			content, err := os.ReadFile(hook)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantOverwrite {
				if !strings.Contains(string(content), "Hook created by Ready") {
					t.Errorf("hook was not replaced:\n%s", content)
				}
			} else if string(content) != original {
				t.Errorf("hook changed without confirmation:\n%s", content)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(hook)
				if err != nil {
					t.Fatal(err)
				}
				if executable := info.Mode()&0o100 != 0; executable != tt.wantOverwrite {
					t.Errorf("executable = %v, want %v", executable, tt.wantOverwrite)
				}
			}
		})
	}
}

func TestHookInstallationErrors(t *testing.T) {
	binary := buildReady(t)
	env := readyTestEnv(binary)

	for _, tt := range []struct {
		name    string
		blocked bool
	}{
		{name: "not a Git repository"},
		{name: "hooks path is a file", blocked: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			blocked := filepath.Join(dir, "blocked")
			if tt.blocked {
				runTestCommand(t, dir, env, "git", "init", "-q", "--template=")
				writeTestFile(t, blocked, []byte("keep\n"))
				runTestCommand(t, dir, env, "git", "config", "core.hooksPath", blocked)
			} else if err := os.MkdirAll(filepath.Join(dir, ".git", "hooks"), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(binary, "init")
			cmd.Dir = dir
			cmd.Env = env
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), "Error installing hook:") {
				t.Errorf("expected installation failure, got %v\n%s", err, output)
			}
			if _, err := os.Stat(filepath.Join(dir, ".git", "hooks", "pre-commit")); !os.IsNotExist(err) {
				t.Errorf("unexpected default hook: %v", err)
			}
			if tt.blocked {
				content, err := os.ReadFile(blocked)
				if err != nil {
					t.Fatal(err)
				}
				if string(content) != "keep\n" {
					t.Errorf("existing file changed to %q", content)
				}
			}
		})
	}
}

func TestInterruptedTask(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sending interrupt and termination signals is not supported on Windows")
	}

	binary := buildReady(t)
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, "ready.yaml"), []byte("tasks:\n  - name: wait\n    command: echo started > started; sleep 2\n"))
			var output strings.Builder
			cmd := exec.Command(binary, "-all")
			cmd.Dir = dir
			cmd.Env = readyTestEnv(binary)
			cmd.Stdout = &output
			cmd.Stderr = &output
			cmd.WaitDelay = 5 * time.Second
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			})

			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("task did not start")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			err := cmd.Wait()
			if _, ok := err.(*exec.ExitError); !ok {
				t.Fatalf("interrupted Ready returned %v, want a nonzero exit status\n%s", err, output.String())
			}
			if !strings.Contains(output.String(), "Ready stopped") {
				t.Errorf("missing interruption message:\n%s", output.String())
			}
		})
	}
}

func TestTaskSelection(t *testing.T) {
	binary := buildReady(t)
	env := readyTestEnv(binary)
	tasks := []*task{
		{Name: "root", Command: "echo selected"},
		{Name: "dot-root", Directory: ".", Command: "echo selected"},
		{Name: "app", Directory: "app", Command: "echo selected"},
		{Name: "dot-app", Directory: "./app", Command: "echo selected"},
		{Name: "trailing-app", Directory: "app/", Command: "echo selected"},
		{Name: "nested", Directory: filepath.FromSlash("app/sub"), Command: "echo selected"},
		{Name: "unicode", Directory: "café", Command: "echo selected"},
	}
	data, err := yaml.Marshal(config{Tasks: tasks})
	if err != nil {
		t.Fatal(err)
	}

	const rootTasks = "root,dot-root"
	const appTasks = rootTasks + ",app,dot-app,trailing-app"
	for _, tt := range []struct {
		name        string
		file        string
		change      string
		destination string
		all         bool
		gitWarning  bool
		wantTasks   string
	}{
		{name: "no staged changes"},
		{name: "no staged changes with Git warning", gitWarning: true},
		{
			name:   "unstaged changes only",
			file:   "app/file.txt",
			change: "unstaged",
		},
		{
			name:      "added file",
			file:      "new.txt",
			change:    "add",
			wantTasks: rootTasks,
		},
		{
			name:      "modified file",
			file:      "app/file.txt",
			change:    "modify",
			wantTasks: appTasks,
		},
		{
			name:       "modified file with Git warning",
			file:       "app/file.txt",
			change:     "modify",
			gitWarning: true,
			wantTasks:  appTasks,
		},
		{
			name:      "deleted root file",
			file:      "root.txt",
			change:    "delete",
			wantTasks: rootTasks,
		},
		{
			name:      "deleted scoped file",
			file:      "app/file.txt",
			change:    "delete",
			wantTasks: appTasks,
		},
		{
			name:      "same directory name elsewhere",
			file:      "other/app/file.txt",
			change:    "modify",
			wantTasks: rootTasks,
		},
		{
			name:      "sibling directory with shared prefix",
			file:      "app-other/file.txt",
			change:    "modify",
			wantTasks: rootTasks,
		},
		{
			name:      "nested directory with native separators",
			file:      "app/sub/file.txt",
			change:    "modify",
			wantTasks: appTasks + ",nested",
		},
		{
			name:        "renamed out of directory",
			file:        "app/file.txt",
			change:      "rename",
			destination: "other/moved.txt",
			wantTasks:   appTasks,
		},
		{
			name:        "renamed into directory",
			file:        "other/file.txt",
			change:      "rename",
			destination: "app/moved.txt",
			wantTasks:   appTasks,
		},
		{
			name:      "directory quoted by Git",
			file:      "café/new.txt",
			change:    "add",
			wantTasks: rootTasks + ",unicode",
		},
		{
			name:      "all without staged changes",
			all:       true,
			wantTasks: appTasks + ",nested,unicode",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			runTestCommand(t, dir, env, "git", "init", "-q")
			runTestCommand(t, dir, env, "git", "config", "user.name", "Ready Test")
			runTestCommand(t, dir, env, "git", "config", "user.email", "ready@example.invalid")
			runTestCommand(t, dir, env, "git", "config", "core.autocrlf", "false")
			for _, file := range []string{
				"root.txt", "app/file.txt", "app/sub/file.txt", "other/app/file.txt",
				"app-other/file.txt", "other/file.txt", "café/existing.txt",
			} {
				path := filepath.Join(dir, filepath.FromSlash(file))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, path, []byte("original\n"))
			}
			runTestCommand(t, dir, env, "git", "add", ".")
			runTestCommand(t, dir, env, "git", "commit", "-qm", "initial")
			if tt.gitWarning {
				runTestCommand(t, dir, env, "git", "config", "core.fsyncObjectFiles", "true")
			}

			switch tt.change {
			case "add", "modify", "unstaged":
				writeTestFile(t, filepath.Join(dir, filepath.FromSlash(tt.file)), []byte("changed\n"))
				if tt.change != "unstaged" {
					runTestCommand(t, dir, env, "git", "add", "--", tt.file)
				}
			case "delete":
				runTestCommand(t, dir, env, "git", "rm", "--", tt.file)
			case "rename":
				runTestCommand(t, dir, env, "git", "mv", "--", tt.file, tt.destination)
			case "":
			default:
				t.Fatalf("unknown change %q", tt.change)
			}
			writeTestFile(t, filepath.Join(dir, "ready.yaml"), data)
			var args []string
			if tt.all {
				args = append(args, "-all")
			}
			output := runTestCommand(t, dir, env, binary, args...)
			var selected []string
			for _, task := range tasks {
				if strings.Contains(output, "Running task "+task.Name+"...") {
					selected = append(selected, task.Name)
				}
			}
			if got := strings.Join(selected, ","); got != tt.wantTasks {
				t.Errorf("selected tasks = %q, want %q\n%s", got, tt.wantTasks, output)
			}
		})
	}
}

func TestConfigValidation(t *testing.T) {
	binary := buildReady(t)
	const firstTask = "  - name: check\n    command: echo ran> ran\n"

	for _, tt := range []struct {
		name      string
		yaml      string
		wantError string
		wantTasks int
	}{
		{
			name:      "valid tasks",
			yaml:      "tasks:\n" + firstTask,
			wantTasks: 1,
		},
		{
			name:      "duplicate task names",
			yaml:      "tasks:\n" + firstTask + firstTask,
			wantTasks: 2,
		},
		{
			name: "empty task list",
			yaml: "tasks: []\n",
		},
		{
			name:      "empty document",
			wantError: "tasks is required",
		},
		{
			name:      "null document",
			yaml:      "null\n",
			wantError: "tasks is required",
		},
		{
			name:      "missing task list",
			yaml:      "{}\n",
			wantError: "tasks is required",
		},
		{
			name:      "null task list",
			yaml:      "tasks: null\n",
			wantError: "tasks is required",
		},
		{
			name:      "missing task name",
			yaml:      "tasks:\n  - command: echo ran> ran\n",
			wantError: "task 1: name is required",
		},
		{
			name:      "blank task name",
			yaml:      "tasks:\n  - name: '   '\n    command: echo ran> ran\n",
			wantError: "task 1: name is required",
		},
		{
			name:      "missing command",
			yaml:      "tasks:\n  - name: check\n",
			wantError: "task 1 (\"check\"): command is required",
		},
		{
			name:      "blank command",
			yaml:      "tasks:\n  - name: check\n    command: \"\\t \\n\"\n",
			wantError: "task 1 (\"check\"): command is required",
		},
		{
			name:      "null task",
			yaml:      "tasks: [null]\n",
			wantError: "task 1: name is required",
		},
		{
			name:      "null task before valid task",
			yaml:      "tasks:\n  - null\n" + firstTask,
			wantError: "task 1: name is required",
		},
		{
			name:      "null task after valid task",
			yaml:      "tasks:\n" + firstTask + "  - null\n",
			wantError: "task 2: name is required",
		},
		{
			name:      "unknown config field",
			yaml:      "tasks:\n" + firstTask + "unexpected: true\n",
			wantError: "field unexpected not found",
		},
		{
			name:      "unknown task field",
			yaml:      "tasks:\n" + firstTask + "    direcotry: app\n",
			wantError: "field direcotry not found",
		},
		{
			name:      "duplicate YAML field",
			yaml:      "tasks:\n" + firstTask + "    command: echo duplicate\n",
			wantError: "mapping key \"command\" already defined",
		},
		{
			name:      "malformed YAML",
			yaml:      "tasks: [\n",
			wantError: "unmarshalling data",
		},
		{
			name:      "invalid task list type",
			yaml:      "tasks: true\n",
			wantError: "unmarshalling data",
		},
		{
			name:      "later invalid task",
			yaml:      "tasks:\n" + firstTask + "  - name: later\n",
			wantError: "task 2 (\"later\"): command is required",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, "ready.yaml"), []byte(tt.yaml))
			cmd := exec.Command(binary, "-all")
			cmd.Dir = dir
			cmd.Env = readyTestEnv(binary)
			out, err := cmd.CombinedOutput()
			output := string(out)
			if (err != nil) != (tt.wantError != "") {
				t.Fatalf("Ready error = %v, want error %q\n%s", err, tt.wantError, output)
			}
			if tt.wantError != "" && (!strings.Contains(output, "Failed to get config:") || !strings.Contains(output, tt.wantError)) {
				t.Errorf("missing config error %q:\n%s", tt.wantError, output)
			}
			if strings.Contains(output, "panic:") {
				t.Errorf("Ready panicked:\n%s", output)
			}
			if got := strings.Count(output, "Running task "); got != tt.wantTasks {
				t.Errorf("started %d tasks, want %d\n%s", got, tt.wantTasks, output)
			}
			_, markerErr := os.Stat(filepath.Join(dir, "ran"))
			if markerErr != nil && !os.IsNotExist(markerErr) {
				t.Fatal(markerErr)
			}
			if ran := markerErr == nil; ran != (tt.wantTasks > 0) {
				t.Errorf("task ran = %v, want %v", ran, tt.wantTasks > 0)
			}
		})
	}
}

func buildReady(t *testing.T) string {
	t.Helper()
	name := "ready"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(t.TempDir(), name)
	runTestCommand(t, ".", os.Environ(), "go", "build", "-o", binary, ".")
	return binary
}

func readyTestEnv(binary string) []string {
	var env []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			env = append(env, entry)
		}
	}
	return append(env,
		"PATH="+filepath.Dir(binary)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	)
}

func runTestCommand(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, output)
	}
	return string(output)
}

func writeTestFile(t *testing.T, path string, contents []byte) {
	t.Helper()
	if err := os.WriteFile(path, contents, 0o644); err != nil {
		t.Fatal(err)
	}
}
