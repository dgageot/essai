# Essai

Run one agent against reusable scenarios. A **campaign** chooses the scenarios,
commands and judge. Each **scenario** specifies the question and expectations.
An optional **fixture** directory supplies the initial files for each attempt.

```sh
go build -o essai .
./essai list examples/parallel.yaml
./essai run --validate examples/parallel.yaml
./essai run examples/parallel.yaml > attempts.jsonl
```

This example is offline. `list` and `run --validate` never launch commands.
Without a path Essai reads `essai.yaml` in the current directory. Only run
trusted YAML: setup, run, checks, teardown and judge commands can execute on
your computer.

## Campaigns

```yaml
scenarios: [scenarios/**/*.yaml]
exclude: [scenarios/experimental/**]
tags:
  include: [coding, docker]
  exclude: [slow]
run:
  command: [codex, exec, --json, --ephemeral, --skip-git-repo-check, '{args}', '-']
  output: codex
concurrency: 8
repeat: 3
timeout: 5m
judge:
  command: [codex, exec, --ephemeral, --skip-git-repo-check, --sandbox, read-only, '-']
  concurrency: 2
  batch: true
limits:
  duration: 1h
  rate: 2
  errors: 10
output: jsonl
results: .essai/results
```

All settings except `scenarios` and `run.command` are optional. Paths are
relative to the campaign. Selectors are evaluated in order; each glob expands
in lexical order and overlapping files run once. Each selector must match.
Only selectors and exclusions are patterns: escape a literal `*?[{` with a
backslash. The directory of the campaign is never read as a pattern.
An included tag matches **any** of the requested tags; exclusion wins. The
final set must be nonempty and scenario names must be unique.

```yaml
# scenarios/file.yaml
name: uppercase
tags: [coding]
fixture: ../fixtures/uppercase
input: Write an uppercase copy of input.txt to output.txt. Reply with the new filename.
expect:
  equals: output.txt
  checks:
    converted: [grep, -qx, HELLO, output.txt]
  criteria:
    - The reply names the new file without additional commentary.
```

`fixture` is relative to the scenario file. `name` defaults to the file stem.
`args` is an optional list. Use `{args}` as a whole argument to insert the list
without shell interpolation. The question goes to stdin unless `{input}` is a
whole argument. `{config_dir}/...` resolves paths relative to the declaring YAML.
`run.output` and `judge.output` describe command stdout: `text` (default),
`codex`, `docker-agent` or `json` (`response`, optional `tools`, `cost`,
`input_tokens`, `output_tokens`). See [examples](examples/).

## Execution

- `before` and `after` are command lists run once per invocation with work to do,
  in their own shared temporary directory. Use `before` for image pulls.
- Each attempt gets a unique `{name}` and `{workspace}`. Essai copies the fixture,
  then executes `setup`, `run`, checks, judge and `teardown`. Cleanup runs even on
  failure or Ctrl-C, with a separate one-minute deadline per cleanup list.
  `after` waits for workers to finish. A hard kill cannot guarantee cleanup.
- Commands are argv lists, not shell snippets. Wrap commands explicitly to run
  them in a container or sandbox. Checks run in the local workspace unless
  `check_prefix` wraps them. See [Docker](examples/docker.yaml) and [sbx](examples/sbx.yaml).
  External ports, home directories and caches are not automatically isolated.
- `repeat` and `concurrency` default to 1. Attempts are dispatched in rounds
  (A1, B1, A2, B2), without waiting for round boundaries. Repeats may overlap.
  Concurrency covers each whole attempt. `timeout` defaults to 5m and starts when
  the attempt starts. `judge.concurrency` further bounds simultaneous judge calls.
  An attempt that waits for the judge keeps its place and its workspace, but the
  wait does not count toward its `timeout`. The `judge_wait` timing reports it.
- `limits.rate` spaces attempt starts (attempts/second), not API requests.
  `limits.duration` cancels running work. Error and cost limits stop **new**
  attempts after completed work reaches the limit, so in-flight attempts can
  overshoot. Errors are execution errors, not failed expectations. Zero means
  unlimited.
- `limits.cost` adds up the costs that the agent and the judge report. Both must
  use an output format that reports costs: `json` or `docker-agent`. Essai rejects
  the campaign otherwise, because `text` has no usage and `codex` only reports
  tokens. It also stops the campaign when an answer arrives without a cost.

Checks receive JSON evidence on stdin; exit 0 passes, 1 fails, other errors
are inconclusive. Other expectations include `contains`, `not_contains`, `regex`,
`tools` (multiset F1) and `max_cost`. The judge gets a separate workspace and a
prompt containing evidence and one criterion. It must return JSON with `passed`
(boolean) and `reason` (nonempty string). `batch: true` sends all criteria once
per attempt and expects `{"verdicts":[{"id":1,"passed":true,"reason":"..."}]}`.
Each one-based ID must appear exactly once. An invalid batch scores no criteria.

## Reports and saved runs

Progress goes to stderr, with a live display on a terminal. `output` controls stdout:
`text` (default) shows failures and a summary, `json` spools answers to a private temporary file and writes one ordered report
at the end, and `jsonl` streams one result per attempt in completion order. Use
`jsonl` for large campaigns. The summary includes phase-independent wall time,
median and p95 attempt durations, throughput, reported usage, grouped failures
and per-scenario reliability. Individual records include phase timings and errors.

`results` optionally creates a private directory per run, printed on stderr.
It contains `campaign.yaml`, `metadata.json`, `results.jsonl` (synced after each
attempt) and `summary.json`. These files may contain prompts, responses, commands
and diagnostics. Keep them private. Do not put results inside a fixture or a
scenario glob. Use environment variables rather than embedding secrets in YAML.

```sh
./essai resume <run-directory>
./essai retry <run-directory>
./essai compare <baseline-directory> <candidate-directory>
```

Resume runs missing or interrupted attempts. Retry also reruns the attempts that
ended in an execution error, such as a timeout or a broken sandbox. Neither reruns
a failed expectation: keeping the better of two tries would inflate the scores.
To measure reliability, use `repeat`. Both create a **new** directory and copy retained records;
the original stays intact. Logical attempt counts do not grow. Summaries include
retained results and usage, while wall time, throughput and limits apply to the
new invocation. These are not cumulative billing records. Recovery checks the
original campaign, selected scenario YAML and fixture contents. Keep those files
available and unchanged. External binaries, model versions and referenced scripts
are not frozen. A crash can require rerunning work that had not yet been saved.

Compare uses completed runs with equal repeat counts. It pairs scenarios by name
and matching scenario/fixture hashes, reports unmatched or inconclusive scenarios,
and compares only fully graded pairs. Use the same judge for meaningful comparisons.

Exit codes: `0` success, `1` failed expectations, `2` invalid configuration,
execution error, budget stop or interruption. For partial runs check `complete`,
`planned`, `interrupted` and `not_started`; repeat rates use the full plan and count only scenarios with all attempts finished.
