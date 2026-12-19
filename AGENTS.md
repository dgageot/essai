# Essai

Essai is a Go CLI that evaluates AI agents against reusable scenarios.

## Design

- **Campaign** (`examples/*.yaml`, code in `internal/eval/campaign.go`): one way to run all selected scenarios. Select files by path or glob. Define one `run` command and optional `setup`, `teardown`, and `judge` commands.
- **Scenario** (`examples/scenarios/`, code in `internal/eval/scenario.go`): one YAML file per task. Keep `input`, optional `args`, and all expectations under the scenario. Use `expect.checks` for commands and `expect.criteria` for the judge.
- **Fixture** (`examples/fixtures/`, code in `internal/eval/fixture.go`): optional initial files. Resolve `fixture` relative to the scenario file. Copy it into a fresh workspace for each attempt.

Keep agents and execution environments configurable through YAML. Prefer command examples over new Go integrations. Pass input through stdin unless the command uses `{input}`. Expand `{args}` as separate arguments, never as shell code.

## Development

- `main.go`: signals and process exit. `internal/cli`: commands and reports. `internal/eval`: one file per artifact above, then execution (`scheduler.go`, `run.go`) and scoring (`score.go`, `summary.go`). Tests sit next to the file that they cover. `internal/results`: saved runs, recovery, and comparisons. `internal/agent`: commands and output formats. `internal/workspace`: processes and temporary files.
- Validate the whole campaign before running commands. Always run teardown after setup starts, even on failure or cancellation. Distinguish failed expectations from execution errors.
- Keep campaign data immutable during execution. Only the coordinator updates progress, results, and summaries. See `README.md` for concurrency and recovery semantics.
- Update examples and tests when the YAML format changes. Run `gogo --force` to build, lint, and test with the race detector.
- Run `gogo format` to format Go files and `gogo lint` to run golangci-lint, the shared rubocop-go rules, and `go mod tidy --diff`.
- Use `gogo run -- examples/uppercase.yaml` for an offline test. Use `gogo validate -- examples/codex.yaml` to check a campaign without calling a model.

## Go style

- Separate logical steps with one blank line, including inside loops. Give independent checks, loops, and the final return after a block room to stand out.
- Keep related declarations and assignments together. Keep a call and its `if err != nil` or `if !ok` check together, then leave a blank line before the next step. See `Config.Run` and `environment.prepare` in `internal/agent`.

## Test style

- Group tests into setup, action, and assertions (Given/When/Then). Separate blocks with one blank line, without labeling them with comments.
- Keep the action visible: assign its result to a variable rather than calling the function under test inside `assert` or `require`.
- Skip setup when none is needed. In multi-step tests, follow each action with its own block of assertions.

## Test isolation

- Prefer `io/fs.FS` for read-only inputs so production and tests share the same code. Use `os.DirFS` on disk and `testing/fstest.MapFS` in tests. For campaigns, prefer `eval.LoadFS` over writing YAML and fixtures to a temporary directory.
- For timing and concurrency tests, use `testing/synctest` with a fake `eval.Options.Exec`. Synchronize with channels or `synctest.Wait()` instead of sleeps or polling. Assert exact virtual durations when timing is part of the behavior.
- Keep real files and subprocesses for integration tests that need them, such as `{config_dir}` access, file locking, process termination, and broken pipes. Run these outside `synctest`.
