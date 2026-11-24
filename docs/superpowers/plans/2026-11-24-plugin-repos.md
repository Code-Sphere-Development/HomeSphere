# Plugin-Repos Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the Hue, HA-import and simulator plugins into their own repos. They depend only on a new Go SDK module `sdk/go`.

**Architecture:**
- `pkg/pluginsdk`, `internal/pluginpb`, `internal/pluginutil` and `internal/testkit/fakecore` move into a nested Go module `github.com/Code-Sphere-Development/HomeSphere/sdk/go`.
- The core uses that module through `replace => ./sdk/go`.
- A `contract` package carries the core's command catalog as golden JSON.
- The three plugins become sibling repos that import only the SDK.
- The core drops them. Its e2e run builds the simulator from its repo.

**Tech Stack:** Go 1.27, buf (proto), Docker buildx, Playwright e2e, POSIX sh.

**Spec:** `docs/superpowers/specs/2026-11-24-plugin-repos-design.md`

## Global Constraints

- **SDK:** module path `github.com/Code-Sphere-Development/HomeSphere/sdk/go`, directory `sdk/go`. Packages: `pluginsdk`, `pluginpb`, `pluginutil`, `fakecore`, `contract`.
- **Core module:** keeps the name `smarthome`. Its `go.mod` has `require github.com/Code-Sphere-Development/HomeSphere/sdk/go v0.0.0` and `replace github.com/Code-Sphere-Development/HomeSphere/sdk/go => ./sdk/go`.
- **Plugin repos:**
  - Local sibling directories of the core checkout: `../HSP-Simulator`, `../HSP-Philips-Hue` and `../HSP-HA-Import`.
  - Module paths: `github.com/Code-Sphere-Development/HSP-Simulator`, `github.com/Code-Sphere-Development/HSP-Philips-Hue` and `github.com/Code-Sphere-Development/HSP-HA-Import`.
  - Plugin IDs stay `simulator`, `hue` and `hass`. Manifest versions stay as they are.
- **Plugin repo layout:**
  - Go `package main` at the repo root.
  - Plugin files under `plugin/` (`plugin.yaml`, `schema.json`, `i18n/`, `ui/` where present).
  - Binary `plugin/plugin-<id>` (gitignored).
  - `go.work` gitignored. `dist/` gitignored.
- **Plugin repo Makefile targets:** `build`, `test`, `check`, `package`.
  - `SMARTHOME ?= smarthome` is the core binary used by `check` and `package`.
  - `PLATFORMS ?= linux/amd64 linux/arm64`.
- **Plugin repo `go.mod` before the push:** `require github.com/Code-Sphere-Development/HomeSphere/sdk/go v0.0.0-00010101000000-000000000000`. A local `go.work` uses `<core>/sdk/go`; the README explains this. Pinning the real pseudo-version is the closing step, not a task.
- **No imports in plugin repos:** no `smarthome/...` import (enforced by a `grep` step in each plugin task).
- **Pushing:**
  - No push and no `gh repo create` inside tasks. Those happen only in the closing step.
  - Commit per task on the core branch `plugin-repos`. In plugin repos, commit on `main`.
- **Commit messages:** end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- **Language:** user-visible texts in German and English (i18n JSON). READMEs in German, technical terms may stay English.
- **No new tools:** do not install `git-filter-repo` or other tools. Use `git filter-branch`.
- **Never** connect to a real Home Assistant, never read credentials, and keep secrets out of files.

## Review Focus

1. **Docker build with the `replace`:**
   - Risk: `make docker` fails because `sdk/go` is not in the build context before `go mod download`.
   - Expectation: the image builds, and Zigbee and Matter still run.
2. **e2e without a sibling checkout:**
   - Risk: `e2e/run.sh` with no `../HSP-Simulator` must clone, or fail with a clear message, not a cryptic Go error.
   - Expectation: a clear message naming `SIMULATOR_SRC`/`SIMULATOR_REF`.
3. **Simulator ownership in the e2e image:**
   - Risk: the launcher refuses plugin trees that are not root-owned or that are group/other-writable.
   - Expectation: the derived image sets owner root and modes 0755/0644, as the main Dockerfile does.
4. **HA-import page without the plugin:**
   - Expectation: a clear install hint, not an empty list or a raw error code.
5. **Stale `contract/commands.json`:**
   - Risk: a core change to `internal/devices` commands without updating the JSON.
   - Expectation: the golden test fails and names `-update`.

---

### Task 1: Go SDK module `sdk/go`

**Files:**
- Create: `sdk/go/go.mod`, `sdk/go/go.sum`.
- Move (`git mv`):
  - `pkg/pluginsdk/*` → `sdk/go/pluginsdk/`
  - `internal/pluginpb/*` → `sdk/go/pluginpb/`
  - `internal/pluginutil/*` → `sdk/go/pluginutil/`
  - `internal/testkit/fakecore/*` → `sdk/go/fakecore/`
- Modify:
  - `go.mod` (require + replace) and `go.sum`.
  - `proto/plugin/v1/plugin.proto` (`go_package`) and `buf.gen.yaml` (out/opt to `sdk/go/pluginpb` with `module=github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb`).
  - Every importer:
    - `internal/plugins/*`, `internal/mqtt/plugin_session_test.go`, `internal/matterit/*`
    - `cmd/sdk-testcore`, `cmd/plugin-*`, `cmd/fake-market-plugin`
    - `internal/plugins/testdata/fakeplugin`
  - `deploy/Dockerfile`: the `build` stage copies `sdk/go/` before `go mod download`.
  - `Makefile`: `go test ./...` must also run the SDK module. Add `cd sdk/go && go test ./...` to the `test` target.

**Interfaces:**
- Produces import paths:
  - `github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk`
  - `.../sdk/go/pluginpb`
  - `.../sdk/go/pluginutil`
  - `.../sdk/go/fakecore`
- Exported API is unchanged.

- [ ] **Step 1: Move the packages, write `sdk/go/go.mod` and add the require/replace in the root `go.mod`.**
  - `sdk/go` requires only grpc and protobuf at the versions the root uses.
  - The root keeps working as before.
- [ ] **Step 2: Rewrite the imports.**
  - Rewrite `smarthome/pkg/pluginsdk`, `smarthome/internal/pluginpb`, `smarthome/internal/pluginutil` and `smarthome/internal/testkit/fakecore` to the new paths in all `.go` files.
  - Then run `gofmt -l .`. Expected: no output.
- [ ] **Step 3: Regenerate the code with `make proto`.**
  - Expected: the generated files differ from the moved ones only in package path comments and the import path.
  - Run `git diff --stat`.
- [ ] **Step 4: Run the tests.**
  - Run: `go vet ./... && go test ./... && (cd sdk/go && go vet ./... && go test ./...)`. Expected: all PASS.
  - Run: `grep -rn '"smarthome/' sdk/go`. Expected: no output.
- [ ] **Step 5: Check the Docker build stage.**
  - Run: `docker buildx build -f deploy/Dockerfile --target build --load -t sh-build-check .`. Expected: success.
- [ ] **Step 6: Commit.**
  - Message: `SDK: Go-Plugin-SDK als eigenes Modul sdk/go`.

### Task 2: Command catalog `contract`

**Files:**
- Create:
  - `sdk/go/contract/contract.go`, `sdk/go/contract/commands.json` and `sdk/go/contract/contract_test.go`.
  - `internal/devices/contract_test.go` (golden test; the core may import the SDK).
- Read first:
  - `internal/devices/captypes.go` and the files that define `Commands`, `CommandSpec`, `DisplayType` and `DisplayCompatible`.
  - The contract tests in `cmd/plugin-hass/mapping_test.go` (around lines 354 and 614) and `cmd/plugin-simulator/devices_test.go` (lines 102-105, 241-259 and 291). These define what the catalog must answer.

**Interfaces:**
- Produces package `contract`. Exact names are the implementer's choice, but every check those plugin tests make today must be expressible with it:
  - All capability types with their commands.
  - Each command's parameters with kind `number`/`color`/`string` and their bounds.
  - Which display types are compatible with which capability type.
- The data comes only from the embedded `commands.json`.

- [ ] **Step 1: Write the golden test in `internal/devices/contract_test.go`.**
  - It marshals the core catalog into the JSON shape (indented, stable key order, sorted lists) and compares it with `../../sdk/go/contract/commands.json`.
  - The flag `-update` rewrites the file.
  - On mismatch the failure message contains `go test ./internal/devices -run TestContract -update`.
- [ ] **Step 2: Implement `contract` and generate `commands.json`.**
  - Run the golden test with `-update`, then without it. Expected: PASS.
- [ ] **Step 3: Add `contract_test.go` in the SDK.**
  - The embedded catalog parses.
  - It has at least the types `light`, `switch`, `climate` and `lock`.
  - `light` has a command with a `color` parameter.
- [ ] **Step 4: Switch the in-core plugin tests (still present) to `contract`.**
  - `cmd/plugin-hass/mapping_test.go` and `cmd/plugin-simulator/devices_test.go` move from `internal/devices` to `contract`.
  - Run: `go test ./cmd/plugin-hass ./cmd/plugin-simulator ./internal/devices && (cd sdk/go && go test ./...)`. Expected: PASS.
- [ ] **Step 5: Commit.**
  - Message: `SDK: Befehlskatalog des Kerns als contract (Golden-JSON)`.

### Task 3: Core tests no longer read plugin directories

**Files:**
- Modify:
  - `internal/app/app_test.go` and `internal/app/guest_test.go`: use `internal/plugins/testdata/fakeplugin` instead of the simulator.
  - `internal/plugins/testdata/fakeplugin/main.go`: extend it, if needed, with the devices those tests rely on. Rename device names in the tests if that is simpler.
  - `internal/api/plugins_hue_test.go`: copy from `internal/api/testdata/hue/` (a frozen copy of today's `plugins/hue` without the binary: `plugin.yaml`, `schema.json`, `i18n/`, `ui/`).
  - `internal/api/haimport_test.go` and `internal/automations/haimport/helpers_test.go`: read fixtures from `internal/automations/haimport/testdata/` (copied from `cmd/plugin-hass/testdata`, only the files these tests read).

**Interfaces:** none new.

- [ ] **Step 1: Make the edits above.**
- [ ] **Step 2: Prove the core tests no longer touch the plugin directories.**
  - Run: `grep -rn 'plugins/simulator\|plugins/hue\|plugins/hass\|cmd/plugin-simulator\|cmd/plugin-hue\|cmd/plugin-hass' internal/ --include=*_test.go`. Expected: no output.
- [ ] **Step 3: Run the tests.**
  - Run: `go test ./...`. Expected: PASS. Also run `go test -race ./internal/app ./internal/api`. Expected: PASS.
- [ ] **Step 4: Commit.**
  - Message: `Tests: Kern-Tests ohne Plugin-Verzeichnisse`.

### Task 4: Repo HSP-Simulator

**Files (in `../HSP-Simulator`, new repo):**
- From history:
  - `main.go`, `devices.go`, `stream.go` and the rest of `cmd/plugin-simulator`, at the root.
  - `plugin/` (from `plugins/simulator`).
- Create: `go.mod`, `go.sum`, `Makefile`, `README.md`, `.gitignore` (`/plugin/plugin-simulator`, `/dist/`, `/go.work`, `/go.work.sum`).

**Interfaces:**
- Consumes `pluginsdk` and `contract` from Tasks 1-2.

- [ ] **Step 1: Import the history.**
  1. `git clone --no-local <core> /tmp-dir-in-scratchpad`.
  2. In the clone: `git filter-branch --index-filter 'git rm -r --cached --ignore-unmatch -q -- . && git reset -q $GIT_COMMIT -- cmd/plugin-simulator plugins/simulator' --prune-empty -- --all`.
  3. Clone the result to `../HSP-Simulator` on branch `main`, with no remote.
- [ ] **Step 2: Restructure with `git mv` into the layout above.**
  - Add `go.mod` (module path and SDK require from the Global Constraints) and `go.work` (`use . <core>/sdk/go`).
  - Run `go mod tidy`.
  - Rewrite the imports to the SDK paths.
  - Drop `manifest_test.go`; `make check` covers it.
- [ ] **Step 3: Write the Makefile.**
  - `build`: `CGO_ENABLED=0 go build -trimpath -o plugin/plugin-simulator .`
  - `test`: `go test ./...`
  - `check`: build, then `$(SMARTHOME) market pack plugin --type plugin --out $$(mktemp -d)/p.tar.gz`
  - `package`: for each `PLATFORMS` entry, cross-build into a staging copy of `plugin/` and pack to `dist/simulator-<version>-<os>-<arch>.tar.gz`. Read the version from `plugin.yaml`.
- [ ] **Step 4: Write the README (German).**
  - What the plugin is for (test and demo devices; the core's e2e tests use it).
  - The test hook `SMARTHOME_TEST_HOOKS`.
  - Development with `go.work`, `GOPRIVATE=github.com/Code-Sphere-Development` and `git config url."git@github.com:".insteadOf https://github.com/`.
  - The `make` targets.
- [ ] **Step 5: Verify.**
  - Run: `grep -rn '"smarthome/' .`. Expected: no output.
  - Run: `go vet ./... && go test ./...`. Expected: PASS.
  - Run: `make check SMARTHOME=<core>/bin/smarthome` (after `make build` in the core). Expected: pack succeeds.
  - Run: `make package SMARTHOME=<core>/bin/smarthome && ls dist`. Expected: two archives.
- [ ] **Step 6: Commit in the plugin repo.**
  - Message: `Eigenes Repo: Aufbau, Go-Modul, Makefile, README`.

### Task 5: Repo HSP-Philips-Hue

Same procedure as Task 4 for `cmd/plugin-hue` and `plugins/hue`, in `../HSP-Philips-Hue`.

- **Files:** go code at the root, `plugin/` (with `ui/hue-page.js`), `go.mod`, `Makefile`, `README.md` and `.gitignore` (`/plugin/plugin-hue`).
- **Imports:** `pluginutil` (`SeqGen`, `NewSeqGen`, `HexToXY`, `XYToHex`) now comes from the SDK.
- **Tests:** drop `manifest_test.go` (covered by `make check`). Keep all other tests.
- **README:** what the plugin does (Philips Hue Bridge v2, pairing by the link button) and where its data lives (`<data>/plugins/hue/hue.json`, from `docs/betrieb.md`).

- [ ] **Step 1:** Import the history with the filter-branch paths `cmd/plugin-hue plugins/hue`.
- [ ] **Step 2:** Restructure, add the module, rewrite the imports and drop the manifest test.
- [ ] **Step 3:** Write the Makefile (as in Task 4, binary `plugin-hue`, package `hue-<version>-…`).
- [ ] **Step 4:** Write the README.
- [ ] **Step 5:** Verify with the same four commands as Task 4 Step 5. Expected: same results.
- [ ] **Step 6:** Commit with the message `Eigenes Repo: Aufbau, Go-Modul, Makefile, README`.

### Task 6: Repo HSP-HA-Import

Same procedure as Task 4 for `cmd/plugin-hass` and `plugins/hass`, in `../HSP-HA-Import`.

- **Files:** go code at the root, `testdata/` with the fixtures, `plugin/`, `go.mod`, `Makefile`, `README.md` and `.gitignore` (`/plugin/plugin-hass`).
- **`host_test.go`** (full in-process core) is rewritten against `fakecore`:
  - Keep every check that is about the plugin's protocol behaviour: devices upserted, state, commands to HA service calls, actions such as `list_automations`, stream, snapshot.
  - Use the existing fake HA server in the tests.
  - A check that needs the real core (policy, registry, settings) is dropped. Each dropped check gets a one-line note in the task report.
- **Other tests:**
  - `mapping_test.go` already uses `contract` (Task 2).
  - Drop `manifest_test.go`.
- **README:** what the plugin does (bridge to an existing Home Assistant and source for the HA import of automations), that the core's page Verwaltung › System › HA-Import needs it, and the action contract `list_automations`. It also says that it needs a dedicated HA user/token which the owner creates.

- [ ] **Step 1:** Import the history with the filter-branch paths `cmd/plugin-hass plugins/hass`.
- [ ] **Step 2:** Restructure, add the module, rewrite the imports, rewrite `host_test.go` on `fakecore` and drop the manifest test.
- [ ] **Step 3:** Write the Makefile (as in Task 4, binary `plugin-hass`, package `hass-<version>-…`).
- [ ] **Step 4:** Write the README.
- [ ] **Step 5:** Verify with the same four commands as Task 4 Step 5. Also run `go test -race ./...`. Expected: PASS.
- [ ] **Step 6:** Commit with the message `Eigenes Repo: Aufbau, Go-Modul, Makefile, README`.

### Task 7: Core without the three plugins; e2e with the simulator from its repo

**Files:**
- Delete: `cmd/plugin-simulator`, `cmd/plugin-hue`, `cmd/plugin-hass`, `plugins/simulator`, `plugins/hue` and `plugins/hass`.
- Modify:
  - `Makefile` (`build`).
  - `.gitignore` and `.dockerignore`.
  - `deploy/Dockerfile`:
    - Build only `smarthome`, `plugin-zigbee` and `smarthome-supervisor`.
    - Loop only over `zigbee`.
    - Chmod list.
    - Header comment.
  - `e2e/run.sh`.
  - Create `e2e/Dockerfile.simulator`.
  - `web/src/routes/admin/ha-import/+page.svelte` and i18n `de`/`en`: install hint for `no_plugin`.
  - `docs/betrieb.md`.

**Interfaces:**
- Consumes the simulator repo from Task 4.
- `e2e/run.sh` env:
  - `SIMULATOR_SRC` (default `$REPO_DIR/../HSP-Simulator`)
  - `SIMULATOR_REF` (default `main`, used only when cloning)
  - `IMAGE` (unchanged)
- `e2e/Dockerfile.simulator`:
  - `ARG IMAGE`, `FROM $IMAGE`.
  - Copies `simulator/` from the e2e work dir to `/opt/smarthome/plugins/simulator`, owned by root.
  - Modes 0755 for dirs and the binary, 0644 for files.
  - Uses `USER root` for the copy and restores the base image's user afterwards. Read the base image's `USER` first.

- [ ] **Step 1: Delete the plugins and update the Makefile, ignore files and Dockerfile.**
  - Run: `grep -rn 'plugin-simulator\|plugin-hue\|plugin-hass\|plugins/simulator\|plugins/hue\|plugins/hass' Makefile deploy .gitignore .dockerignore`. Expected: no output.
- [ ] **Step 2: Extend `e2e/run.sh`.**
  1. Resolve the simulator source. If it is missing, clone with `git clone --depth 1 --branch "$SIMULATOR_REF"`. If the clone fails, exit 1 with a message naming `SIMULATOR_SRC` and `SIMULATOR_REF`.
  2. Write `$WORK/go.work` (`go 1.27`, `use <sim>`, `use $REPO_DIR/sdk/go`).
  3. Build `GOWORK=$WORK/go.work CGO_ENABLED=0 GOOS=linux GOARCH=$GOARCH go build -trimpath -o $WORK/simulator/plugin-simulator <sim>`.
  4. Copy `<sim>/plugin/{plugin.yaml,schema.json,i18n,ui}` into `$WORK/simulator/`.
  5. Build the derived image `smarthome-e2e:<pid>` from `e2e/Dockerfile.simulator` and use it instead of `$IMAGE` for the container. Remove the derived image in `cleanup`.
- [ ] **Step 3: Add the HA-import install hint.**
  - When the backend reason is `no_plugin`, the page shows:
    - de: „Das Plugin „HA-Import“ ist nicht installiert. Installiere es über Erweiterungen › Marktplatz oder lege es von Hand in ein Plugin-Verzeichnis.“
    - en: “The “HA import” plugin is not installed. Install it from Extensions › Marketplace or place it in a plugin directory by hand.”
  - Add a Vitest case for that state next to the page's existing tests (or in `web/src/lib/haimport.test.ts` if the logic lives there).
- [ ] **Step 4: Update `docs/betrieb.md`.**
  - Section „Plugins“:
    - Built in are Zigbee and Matter.
    - Hue, HA-Import and Simulator come from their repos (`make package`) through an own marketplace source or a manual `--plugin-dir`.
  - Update note: after the update these three are missing until installed; their data under `<data>/plugins/<id>` stays.
  - Fix the line about `<data>/plugins/hue/hue.json` if needed.
- [ ] **Step 5: Verify.**
  - Run: `go vet ./... && go test ./... && (cd sdk/go && go test ./...)`. Expected: PASS.
  - Run: `cd web && npm run check && npx vitest run`. Expected: 0 errors, all pass.
  - Run: `make build && make docker && make e2e-ui`. Expected: all Playwright tests pass. Report the count.
- [ ] **Step 6: Commit.**
  - Message: `Kern: Hue, HA-Import und Simulator ausgelagert; e2e baut den Simulator aus seinem Repo`.

### Task 8: Repo names HSP-…, branding HomeSphere (added 2026-11-24 at Collin's request)

Collin's decisions:
- The product name is "HomeSphere". The abbreviation is "HSP".
- The plugin repos are named `HSP-Philips-Hue`, `HSP-HA-Import` and `HSP-Simulator`.

Controller rulings (ledger):
- Only user-visible names change.
- These stay as they are: binary `smarthome`, env `SMARTHOME_*`, Go module `smarthome`, data paths, the Docker image tag, and the plugin UI bridge `window.smarthome` (plugin API).

**Files:**
- **Plugin repos (move the directories with `mv`; history stays):**
  - Renames: `../HomeSphere-Simulator` → `../HSP-Simulator`, `../HomeSphere-Hue` → `../HSP-Philips-Hue`, `../HomeSphere-HA-Import` → `../HSP-HA-Import`.
  - In each repo:
    - Module path `github.com/Code-Sphere-Development/<new name>` in `go.mod` and in any self-import.
    - README title and text.
    - Refresh the gitignored `go.work` (core path unchanged).
    - Commit `Repo-Name HSP-…`.
- **Core:**
  - **`e2e/run.sh`:** defaults `SIMULATOR_SRC=$REPO_DIR/../HSP-Simulator` and `SIMULATOR_URL=git@github.com:Code-Sphere-Development/HSP-Simulator.git`. Update the comments.
  - **Repo names in prose:** `docs/betrieb.md`, the spec `docs/superpowers/specs/2026-11-24-plugin-repos-design.md` and this plan's Global Constraints.
  - **HA-import hint (de/en):** name the plugin as the marketplace shows it. De: „Das Plugin „Home Assistant“ (Repo HSP-HA-Import) ist nicht installiert. …“; en accordingly.
  - **Branding "Smarthome" → "HomeSphere" wherever a user sees it:**
    - `web/src/app.html` `<title>`
    - `web/static/manifest.webmanifest` `name` and `short_name` (both "HomeSphere")
    - i18n `app_name` (de/en), and other i18n texts naming the product (e.g. `telegram_intro`: „… mit dem Bot dieser HomeSphere-Installation“)
    - the service-worker fallback title
    - `internal/api/push_handlers.go` test-push title
    - `internal/identity/totp.go` `TOTPIssuer`
    - `internal/notify/telegram/poll.go` link confirmation text
    - `README.md` title and prose
    - `docs/betrieb.md` prose, including the 1Password item name „HomeSphere Marktplatz“ in the examples. Keep the systemd unit `Description=HomeSphere`, the unit file name and the binary unchanged.
  - Update the tests that assert the old strings.
  - Commit `docs/integrationen-roadmap.md` (already written by the controller) in this task's commit.

- [ ] **Step 1: Rename the plugin repos and commit in each.** Run `grep -rn 'HomeSphere-\(Simulator\|Hue\|HA-Import\)' .` in each repo. Expected: no output. Run `go test ./...` in each. Expected: PASS.
- [ ] **Step 2: Make the core changes above.** Run `grep -rIn 'HomeSphere-\(Simulator\|Hue\|HA-Import\)' --exclude-dir=node_modules --exclude-dir=.superpowers .`. Expected: no output, apart from the history in the spec/plan that names the old names on purpose (none expected). Run `grep -rIn 'Smarthome' web/src web/static internal cmd README.md docs/betrieb.md --exclude-dir=dist | grep -v 'SmarthomeBridge\|window.smarthome'`. Expected: no user-visible occurrence left.
- [ ] **Step 3: Verify.** Run `go vet ./... && go test ./... && (cd sdk/go && go test ./...)`, `cd web && npm run check && npx vitest run`, and `make build && make docker && make e2e-ui`. Expected: all pass. Report the counts.
- [ ] **Step 4: Commit in the core.** Message: `Branding HomeSphere; Plugin-Repos heißen HSP-…`.

---

## Closing step (controller, after the final review and merge)

1. Merge `plugin-repos` into `main` with `--no-ff` and push `main` to `origin`.
2. In each plugin repo:
   - Run `GOPRIVATE=github.com/Code-Sphere-Development go get github.com/Code-Sphere-Development/HomeSphere/sdk/go@<main commit>` and `go mod tidy`.
   - Move `go.work` aside and run `go test ./...` without it. Expected: PASS.
   - Commit with the message `SDK-Version festgelegt`.
3. Run `gh repo create Code-Sphere-Development/<Repo> --private --description …` for each plugin repo.
4. Add the remote `origin` (SSH) and push `main`.
