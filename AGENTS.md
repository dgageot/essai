# Essai

Essai is a Go CLI that evaluates AI agents against reusable scenarios.

## Design

- **Campaign** (`examples/*.yaml`): one way to run all selected scenarios. Select files by path or glob. Define one `run` command and optional `setup`, `teardown`, and `judge` commands.
- **Scenario** (`examples/scenarios/`): one YAML file per task. Keep `input`, optional `args`, and all expectations under the scenario. Use `expect.checks` for commands and `expect.criteria` for the judge.
- **Fixture** (`examples/fixtures/`): optional initial files. Resolve `fixture` relative to the scenario file. Copy it into a fresh workspace for each attempt.

Keep agents and execution environments configurable through YAML. Prefer command examples over new Go integrations. Pass input through stdin unless the command uses `{input}`. Expand `{args}` as separate arguments, never as shell code.

## Development

- `main.go`: signals and process exit. `internal/cli`: commands and reports. `internal/eval`: campaign loading, execution, and scoring. `internal/agent`: commands and output formats. `internal/workspace`: processes and temporary files.
- Validate the whole campaign before running commands. Always run teardown after setup starts, even on failure or cancellation. Distinguish failed expectations from execution errors.
- Update examples and tests when the YAML format changes. Run `gogo --force` to build, lint, and test with the race detector.
- Run `gogo format` to format Go files and `gogo lint` to run golangci-lint, the shared rubocop-go rules, and `go mod tidy --diff`.
- Use `gogo run -- examples/uppercase.yaml` for an offline test. Use `gogo validate -- examples/codex.yaml` to check a campaign without calling a model.
