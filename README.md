# Ready

Ready is a program to run tasks on staged files before a commit using a [pre-commit git hook](https://git-scm.com/book/en/v2/Customizing-Git-Git-Hooks).

For example, you can automatically run formatting, linting, and testing when running `git commit`, so you are assured every commit is up to the standards, issues are spotted early, and to avoid any CI pipeline failures down the road.

Tasks are run when there are staged files, by default on the repository root folder or on other folders if specified.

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

The hook stops the commit if a task fails, Ready is interrupted, or a task changes a tracked file. Ready does not stage changes. Review the changes, stage the intended content, and commit again.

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
