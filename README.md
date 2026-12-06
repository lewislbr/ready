# Ready

Ready runs tasks before a commit using a [pre-commit git hook](https://git-scm.com/book/en/v2/Customizing-Git-Git-Hooks).

For example, Ready can run formatting, linting, and tests during `git commit` to catch issues before you commit.

Staged file paths select which tasks run. Commands run against the current working tree, not the staged snapshot. Ready does not pass a staged-file list to commands or hide unstaged or untracked files.

Run `ready` from the repository root directory. Commands run there unless a task specifies `directory`.

At any time, tasks can be run without committing by running `ready`. If there are no staged files, no tasks will be run, but you can use `ready -all` to run all tasks even when no staged files exist.

Additionally, to commit without running any task, the [`-n/--no-verify` git commit flag](https://git-scm.com/docs/git-commit#Documentation/git-commit.txt--n) can be used.

## Instructions

1. Install Ready

You can use Go:

```sh
go install github.com/lewislbr/ready@latest
```

Or download the binary from the [releases page](https://github.com/lewislbr/ready/releases) and place it in your `$PATH`.

2. Install hook

Run `ready init` from any directory inside the repository's working tree.

```sh
ready init
```

`ready init` creates an executable hook in Git's hooks directory. It supports linked worktrees and `core.hooksPath`, and creates the directory if needed.

If a pre-commit hook exists, Ready shows its path and asks before replacing it. Replacing a shared hook affects every repository or worktree that uses it.

The hook stops the commit if Ready fails or `git diff` reports different tracked-file changes after the tasks run. Ready does not stage changes itself. Review any task edits, stage only the intended hunks, and commit again.

After you update Ready, run `ready init` again to update the installed hook. Confirm the overwrite when prompted.

3. Create tasks file

Create `ready.yaml` in the repository root directory.

```yaml
tasks:
  - name: format
    command: gofumpt -l -w .
  - name: lint
    command: staticcheck ./...
```

By default, commands will be run in the root directory, but they can be scoped to nested directories with the `directory` option:

```yaml
tasks:
  - name: format
    command: gofumpt -l -w . # This will run in the root directory (./)
  - name: lint
    directory: app-1
    command: staticcheck ./... # This will run in the app-1 directory (./app-1)
  - name: lint
    directory: app-2
    command: staticcheck ./... # This will run in the app-2 directory (./app-2)
```

Without `-all`, a scoped task runs only for staged changes in its directory or subdirectories. Deletions count as changes. A move affects both its old and new directories.

`app-1`, `./app-1`, and `app-1/` select the same directory. Use `.` or omit `directory` to select changes anywhere in the repository.

## YAML file reference

```yaml
tasks: # Array of tasks to be run (required)
  - name: format # Name of the task (required)
    directory: app-1 # Directory where to run the command (optional)
    command: gofumpt -l -w . # Command to run (required)
```

The `tasks` list is required. Use `tasks: []` to run no tasks. Each task requires a non-blank `name` and `command`.

Ready rejects empty or null configurations, unknown fields, and duplicate YAML keys. It checks all tasks before execution and exits with a nonzero status if the configuration is invalid.

## Partial staging

If a file has both staged and unstaged edits, commands see the complete working-tree file, including both. Checks can pass or fail because of unstaged edits. A successful run does not prove that the staged snapshot passes the same checks.

Ready does not stash unstaged edits, restore files from the index, or stage task edits itself. Task changes remain in the working tree for you to review. The hook's change check covers tracked-file diffs; it does not detect new untracked files.

## Supported platforms

The release workflow builds these targets:

| Operating system | Architectures | Task shell   |
| ---------------- | ------------- | ------------ |
| Linux            | amd64, arm64  | `/bin/sh -c` |
| macOS            | amd64, arm64  | `/bin/sh -c` |
| Windows          | amd64, arm64  | `cmd /C`     |

Git and `ready` must be on `$PATH` when the hook runs. On Windows, use Git for Windows to provide the hook's POSIX `sh`. Install each task's tools separately and use commands that work with the platform's shell.

Building from source requires Go 1.27 or newer.

## Exit codes

These codes apply to the `ready` CLI:

| Code | Meaning                                                                                                              |
| ---- | -------------------------------------------------------------------------------------------------------------------- |
| `0`  | Success or a valid run with no tasks to run. Includes help, version output, and declining the hook overwrite prompt. |
| `1`  | Configuration, Git, hook-installation, or task failure. Also returned when Ready handles SIGINT or SIGTERM.          |
| `2`  | Invalid command-line flags or flag values.                                                                           |

Task failures return `1`; the command's original exit code is not preserved. Tasks run in listed order and stop at the first failure.

The installed hook also exits nonzero if the tracked-file diff changes or a Git diff check fails. Direct `ready` and `ready -all` runs do not fail solely because a task edits files.

## Example

![example-fail](example-fail.png)

![example-success](example-success.png)

## Contributing

This project started as a way to learn and to solve a need I had. If you think it can be improved in any way, you are very welcome to contribute!

With `gofumpt` and `staticcheck` installed, run the local checks:

```sh
ready -all
```

This runs the tasks in `ready.yaml`. `go fix` and `gofumpt` can change files. Review those changes before you commit.
