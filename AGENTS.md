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

## Test style

- Group tests into setup, action, and assertions (Given/When/Then). Separate blocks with one blank line, without labeling them with comments.
- Keep the action visible: assign its result to a variable rather than calling the function under test inside `assert` or `require`.
- Skip setup when none is needed. In multi-step tests, follow each action with its own block of assertions.
