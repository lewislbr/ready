package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v2"
)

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
