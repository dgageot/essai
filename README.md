# Essai

Run one agent against reusable scenarios. A **campaign** chooses the scenarios,
commands and judge. Each **scenario** specifies the question and expectations.
An optional **fixture** directory supplies the initial files for each attempt.

```sh
go build -o essai .
./essai list examples/parallel.yaml
./essai run --validate examples/parallel.yaml
./essai run examples/parallel.yaml > attempts.jsonl
./essai history
./essai inspect latest --case greeting
```

This example is offline. `list` and `run --validate` never launch commands.
Without a path Essai reads `essai.yaml` in the current directory. Only run
trusted YAML: setup, run, checks, teardown and judge commands can execute on
your computer.

## Install

Building Essai requires Go 1.27.5 or later. With `GOTOOLCHAIN=auto`, Go
downloads the required toolchain if needed.

Run `gogo install` (or `go install .`) from the repository. Go installs `essai`
in `go env GOBIN`, or in `$(go env GOPATH)/bin` if GOBIN is empty. Make sure
that directory is on `PATH`, then run `essai --help` from any directory.
Use `essai run --help` (or `essai help run`) for command-specific options.
See `essai completion --help` to generate completions for your shell.

## Select a smaller run

```sh
./essai list examples/uppercase.yaml --tag offline
./essai run examples/uppercase.yaml --case greeting --repeat 5 --concurrency 2
./essai run examples/uppercase.yaml --case greeting --case squeeze
./essai run --validate examples/uppercase.yaml --tag offline --repeat 3
```

Repeat `--case` to select several exact names in campaign order, once each.
Repeat `--tag` to match any requested tag. When combined, both filters must
match. Every requested name must survive the filters; a typo is an error.
Essai validates the whole campaign first and rejects an empty selection.
`--repeat` and `--concurrency` take positive integers. Options can go before
or after the path. `list` and `run --validate` do not save runs.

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
  repeat: 1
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
per grading round and expects `{"verdicts":[{"id":1,"passed":true,"reason":"..."}]}`.
Each one-based ID must appear exactly once. An invalid batch scores no criteria.

## Agent stability vs. judge agreement

Use `--repeat K` (campaign `repeat`) to generate K answers per scenario. For a
complete run Essai reports the percentage of scenarios that passed **at least
once** (`pass@K`) and **every time** (`pass^K`). For example, with three
scenarios passing 3/3, 1/3 and 0/3 times, pass@3 is 66.7% and pass^3 is 33.3%.
A mixed pass/fail scenario is flaky; an execution error makes it inconclusive.
These are end-to-end results, so judge variation can also cause flakiness.

Use `--judge-repeat N` (`judge.repeat`, default 1) to grade **the same answer**
N times, without repeating the agent, setup or checks. Each grading round gets
the same input, answer and criteria in a fresh workspace. The first verdict
scores each criterion. Later verdicts do not overturn it. Invalid verdicts or
command failures are execution errors, not votes. All calls count toward judge
usage, cost and the same attempt timeout. Keep the judge stateless and disable
response caching when measuring variation.

```sh
# Offline plan: 1 scenario × 5 answers × 3 batched rounds = 15 judge calls.
essai run --validate examples/judge.yaml --repeat 5 --judge-repeat 3
# Remove --validate to actually invoke the configured agent and judge.
essai inspect latest --case 'explain a bind mount'
```

Without batching, multiply by the number of criteria per scenario. Agreement
is the fraction of fully graded **answer/criterion pairs** with unanimous
pass/fail verdicts, not identical explanations. The summary flags criteria
with split votes, even on passing attempts. `inspect` shows every reason;
JSON and JSONL store the rounds in `checks[].judgments`. A split suggests
reviewing the rubric or judge settings. Unanimity alone cannot establish
correctness; check against examples with known good and bad answers.

## Command environments and credentials

`run.env` and `judge.env` are optional maps of environment overrides. For
example, use one client for the agent and a different one for a judge behind
an OpenAI-compatible gateway:

```yaml
run:
  command: [my-agent]
  env:
    MODEL: small
    API_KEY: env://AGENT_KEY
judge:
  command: [my-judge]
  env:
    OPENAI_BASE_URL: https://gateway.example.com/v1
    OPENAI_API_KEY: op://Engineering/LLM Gateway/token
```

- **Literal values** such as the URL are passed as written. No shell, `$VAR`
  or placeholder expansion occurs. Use `''` to set an empty string.
- **`env://NAME`** copies a variable from Essai's environment when the command
  starts. An unset variable is an execution error. This is an alias, not a
  way to hide the original variable from other commands.
- **`op://vault/item/field`** automatically wraps that command with `op run --`.
  Install and authenticate the 1Password CLI with access to the required
  items. One wrapper handles all references, including `op://` values supplied
  via `env://`. The references go in the environment, not in command arguments.
  `op run` also scans inherited variables for references. Keep references in
  the relevant `env` map rather than exporting them globally.

Both commands inherit Essai's environment. Each override applies only to that
command and its subprocesses, not to the other command, hooks or checks.
`list` and `run --validate` check syntax without looking up variables or
launching `op`. The client still handles authentication, model selection and
endpoint configuration. Omit `env` to keep using a client's existing login,
as in [examples/judge.yaml](examples/judge.yaml).

**Use references for secrets.** The saved campaign contains the original
YAML, including literal values. Essai doesn't record the resolved environment,
but command output and diagnostics can be saved. Never print credentials.
A temporary working directory doesn't isolate a command from your login or
vault; use a sandbox or a separate identity for untrusted workloads.

## Reports and saved runs

Terminal reports use green for passes, yellow for failed checks and red for
execution errors. Set `NO_COLOR=1` to disable colors. Redirected streams,
CI and `TERM=dumb` use plain text. YAML diagnostics show the offending line
only on an interactive terminal. `list`, `history` and `compare` adapt tables
to the terminal width and keep plain columns when redirected. Structured
reports never add terminal styles.

Progress goes to stderr. Set `output` in YAML or override it with `run --format`
to choose what goes to stdout:

| Format | Content |
| --- | --- |
| `text` (default) | Failures and a summary |
| `json` | Report streamed from `results.jsonl` at the end, in scenario and attempt order |
| `jsonl` | One result per attempt in completion order, useful for large campaigns |
| `junit` | XML with one test per attempt, separate failures and errors, and an extra error for an incomplete campaign |
| `markdown` | Summary and failing scenarios for a pull request |

```sh
./essai run examples/uppercase.yaml --format junit > results.xml
./essai run examples/uppercase.yaml --format markdown > summary.md
```

Every execution creates a private run directory under `.essai/results` in the
**working directory**. An explicit YAML `results` path is still relative to the
campaign. The run directory is printed on stderr. It contains `campaign.yaml`,
`metadata.json` (including CLI overrides), `results.jsonl` (synced after each
attempt) and `summary.json`. The summary includes wall time, median and p95
attempt durations, throughput, reported usage and per-scenario reliability.

**Keep results private.** Add `.essai/` to your `.gitignore`. Saved runs can
contain inputs, answers, commands and diagnostics. Use environment variables
instead of embedding secrets in YAML. Keep the results directory outside
fixtures; recursive scenario globs skip the saved campaign copies.

```sh
./essai history
./essai inspect latest --failed
./essai inspect <run-id> --case greeting
./essai resume latest
./essai retry <run-directory>
```

Use a directory, an ID from `history` or `latest` (most recently started run).
For custom storage, pass `--results DIR` to any saved-run command to select
where to look up IDs and `latest`. `inspect` defaults to `latest` and reads
only saved files. It shows the run summary and each attempt's input, response,
checks, reasons, phase timings, tools and reported usage. `--failed` shows
failed expectations and execution errors, not successful attempts.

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

Resume and retry use the saved filters, repeat count, concurrency and report
format, not a new selection.

## Compare and gate CI

```sh
./essai compare <baseline-id> latest
./essai compare <baseline-id> latest --fail-on-regression
./essai compare <baseline-id> latest --max-regression 0.02 --format markdown
```

Compare uses completed runs with equal repeat counts. It pairs scenarios by name
and matching scenario/fixture hashes, reports unmatched or inconclusive scenarios,
and compares only fully graded pairs. With repeats, the table includes `pass@K`
and `pass^K` over those pairs. Median latency is for whole attempts. Cost
includes both agent and judge when reported. Use the same judge, batching
and repetition settings on both sides for meaningful time and cost comparisons.

By default, differences are informational. `--fail-on-regression` exits 1 for
any drop in the **overall matched attempt pass rate**. `--max-regression`
enables the same gate with an allowed drop, as a fraction from 0 to 1. For
example, `0.02` allows a drop from 90% to 88% but not to 87%. Improvements
can offset regressions. The gate uses unrounded rates, not the displayed delta.
An incomplete run or no comparable scenarios is an error, not a pass.

The two-sided paired sign test asks whether changes favor one side more often
than expected by chance. Each scenario with a changed pass count gets one
vote, regardless of repetitions or the size of the change. Ties are ignored.
The test assumes independent scenarios and equally likely directions under
the null. A p-value below 0.05 is marked significant. This is informational:
it neither measures the size of a change nor controls the regression gate.

Exit codes: `0` success, `1` failed expectations or regression gate, `2` invalid configuration,
execution error, budget stop or interruption. For partial runs check `complete`,
`planned`, `interrupted` and `not_started`; repeat rates use the full plan and count only scenarios with all attempts finished.
