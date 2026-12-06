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

	"gopkg.in/yaml.v2"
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
	tasks := []task{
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
		wantTasks   string
	}{
		{name: "no staged changes"},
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
