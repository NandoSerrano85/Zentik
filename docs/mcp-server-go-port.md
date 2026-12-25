# Port the MCP server from Python to Go

Status: proposed, 2026-12-24. Baseline: `main` at `6dd4813`.

> This plan is for a different repository, [permission-aware-MCP-server](https://github.com/NandoSerrano85/permission-aware-MCP-server). Every path and test file named here is in that repository. It is kept here because Zentik's phase 1 depends on it.

## Goal

A Go server that behaves exactly like the Python one, proven by the same eval cases, and then replaces it. No feature, tool, message or control changes during the port.

**Why now.** Version 0.3.0 has no release tag, so there are no installed users to migrate. The cost rises with every feature added first.

**What it costs.** 9,781 lines of Python source, plus 13,055 lines of tests and evals to port or re-point. No visible feature ships while it runs.

**What it does not buy.** Speed. The Python server's own time is about 2.3 ms per call at the median (`make quality`, two-core machine, in-memory backend). The gains are one backend language and a single binary to install.

## Rules for whoever builds this

1. Freeze features on the Python server when slice 0 starts. Security fixes go to both.
2. Python is the reference. If the two differ, Go is wrong, unless the difference is written down here and approved.
3. Keep refusal messages, audit outcomes, environment variables, CLI commands and the scope file format identical.
4. Do not start a slice until the gate it depends on passes in CI.
5. Port the test that proves a control before the control. Every entry in `docs/controls.toml` must name a passing Go test or eval case by the end.
6. Never edit an eval case to make Go pass.

## Layout

Hexagonal, beside the Python source until cutover:

```
cmd/ticket-mcp/            entry point and commands
internal/domain/           scopes, risk, approvals, audit chain, sanitizing; no I/O
internal/ports/            TicketBackend, StateStore, ApprovalNotifier, PolicyEngine
internal/service/          every check, in the order service.py applies them
internal/mcpserver/        maps the four tools onto the service
internal/adapters/         sqlite, postgres, sample, servicenow, jira, zendesk, slack, ciba, cedar
internal/remote/           HTTP transport, token checks, approval page
```

## Slices

Slices 2 and 4 can run in parallel once slice 1 passes. Slices 3 and 5 need slice 2.

### Slice 0: make the evals language-neutral

Today `evals/runner.py` imports the Python server and runs it in process, so it cannot test a Go one.

- Drive any server as a separate process over stdio, chosen by a command-line option.
- Give the server a clock the runner can move, available only in a test build.
- Export golden vectors: audit hashes, change fingerprints, sanitizer results and risk levels, as JSON.

**Gate**
- [ ] The Python server passes all 65 cases through the new runner.
- [ ] A deliberately broken Python server still fails the cases it should.
- [ ] A release build has no way to move the clock.

### Slice 1: core over stdio

Domain, service, SQLite state, sample backend, four tools, and the `serve`, `approve`, `audit` and `mode` commands.

**Gate**
- [ ] 65 of 65 eval cases pass.
- [ ] Every golden vector matches.
- [ ] Go verifies an audit log written by Python, and Python verifies one written by Go.
- [ ] The property tests in `tests/test_properties.py` have Go fuzz equivalents.
- [ ] The tool list matches `docs/tool-list.json` in names, descriptions, hints and argument rules.

### Slice 2: remote mode and PostgreSQL

Streamable HTTP, token checks, client credentials, PostgreSQL state using the existing SQL migrations unchanged, shared rate limits.

**Gate**
- [ ] The cases in `tests/test_state_contract.py` pass on both SQLite and PostgreSQL.
- [ ] Every refusal in `tests/test_remote.py`, `tests/test_identity.py` and `tests/test_machine_clients.py` is refused in Go: wrong audience, wrong issuer, expired, unsigned, missing scope, unknown subject.
- [ ] 16 sessions at once: no errors, and one unbroken audit chain.

### Slice 3: approval channels

Approval page and console, Slack, push approval. Serve the existing HTML, CSS and JavaScript files unchanged.

**Gate**
- [ ] Terminal, page, Slack and push show the same change in the same words.
- [ ] Two operators approving at the same moment are both recorded.
- [ ] A forged or replayed Slack press is refused and logged.

### Slice 4: ticketing backends

ServiceNow, Jira and Zendesk, one lane each.

**Gate**
- [ ] Each adapter sends the same requests as Python in its contract tests: path, query, fields, authentication.
- [ ] No error or log line carries a credential or a site address.
- [ ] Redirects are not followed.

### Slice 5: tenants, checkpoints, tracing, Cedar

**Gate**
- [ ] The cases in `tests/test_tenancy.py` pass, including a query that forgets to filter.
- [ ] A checkpoint signed by either server verifies with the other.
- [ ] Traces hold no arguments, results or exception text.
- [ ] Cedar: see "Open decisions".

### Slice 6: cutover

**Gate**
- [ ] `make quality` limits hold for Go.
- [ ] `docs/controls.toml`, the README, the threat model and the release workflow describe the Go server.
- [ ] The last Python commit is tagged, and the Python source is removed in its own pull request.

## Where Go will quietly differ

| Python behavior | Go trap | What to do |
|---|---|---|
| `json.dumps` escapes every non-ASCII character and writes `1000000.0` | `encoding/json` keeps UTF-8, escapes `<`, `>` and `&`, and writes `1000000` | Write a small canonical encoder. Tested: the standard encoder matched 8 of 5,000 varied audit entries; a compatible one matched all 5,000 |
| Lengths and cuts count characters | `len` and slicing count bytes | Count runes, and never cut inside one |
| `casefold()` compares states and priorities | `strings.ToLower` and `EqualFold` treat some letters differently | Use full Unicode case folding, with vectors for letters such as `ß` |
| `unicodedata` categories decide which invisible characters are refused | Go's Unicode tables may be a different version | Compare every code point once, and record any difference |
| `httpx` does not follow redirects by default | `http.Client` does | Refuse redirects in one shared client |
| A mistyped argument is refused and audited; an unknown extra one is ignored | A schema generated from a Go struct may refuse the extra one | Match Python: write the tool schemas by hand, and test both cases |
| Tokens are compared in constant time | `==` is not | Use `crypto/subtle` |

## Libraries

- **MCP:** `github.com/modelcontextprotocol/go-sdk`. Checked in its source on 2026-12-24: the 2026-07-28 specification, stateless HTTP, bearer-token checks with scopes, server middleware and tool annotations are all present. It needs Go 1.26 or newer.
- **Cedar:** `github.com/cedar-policy/cedar-go`. Its README says the schema validator is still experimental, and that the formatter and partial evaluation are missing.
- **SQLite, PostgreSQL, JWT:** choose in slice 1 and slice 2, and record why.

## Open decisions

1. **Cedar.** The Python server checks policies against a schema at startup. In Go that would rest on an experimental validator. Recommendation: ship without Cedar, and add it back once the validator is stable.
2. **Installing.** The package is described for PyPI today. Decide between release binaries, a container image, or both, and check which of them the MCP Registry accepts.
