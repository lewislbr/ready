package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestHookSafety(t *testing.T) {
	binary := buildReady(t)
	env := readyTestEnv(binary)

	for _, tt := range []struct {
		name        string
		unstaged    []byte
		command     string
		wantFailure bool
		wantMessage string
	}{
		{
			name:    "unchanged files",
			command: "echo checked",
		},
		{
			name:     "unchanged existing unstaged changes",
			unstaged: []byte("before\n"),
			command:  "echo checked",
		},
		{
			name:        "new unstaged changes",
			command:     "echo after> tracked.txt",
			wantFailure: true,
			wantMessage: "Some files have been modified by the hook",
		},
		{
			name:        "modified existing unstaged text",
			unstaged:    []byte("before\n"),
			command:     "echo after> tracked.txt",
			wantFailure: true,
			wantMessage: "Some files have been modified by the hook",
		},
		{
			name:        "modified existing unstaged binary",
			unstaged:    []byte{0, 1},
			command:     "git show HEAD:replacement.bin > tracked.txt",
			wantFailure: true,
			wantMessage: "Some files have been modified by the hook",
		},
		{
			name:        "failed task",
			command:     "exit 7",
			wantFailure: true,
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
			if (err != nil) != tt.wantFailure {
				t.Fatalf("commit error = %v, want failure = %v\n%s", err, tt.wantFailure, output)
			}
			if !strings.Contains(string(output), tt.wantMessage) {
				t.Errorf("commit output does not contain %q:\n%s", tt.wantMessage, output)
			}
			head := runTestCommand(t, dir, env, "git", "rev-parse", "HEAD")
			if bytes.Equal(head, initialHead) != tt.wantFailure {
				t.Errorf("commit changed HEAD = %v, want %v", !bytes.Equal(head, initialHead), !tt.wantFailure)
			}
			if staged := runTestCommand(t, dir, env, "git", "show", ":tracked.txt"); string(staged) != "staged\n" {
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
			var output bytes.Buffer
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

func runTestCommand(t *testing.T, dir string, env []string, name string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, output)
	}
	return output
}

func writeTestFile(t *testing.T, path string, contents []byte) {
	t.Helper()
	if err := os.WriteFile(path, contents, 0o644); err != nil {
		t.Fatal(err)
	}
}
