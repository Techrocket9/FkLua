# The data stage in Go and Rust

**Status: AS BUILT.** Designed and implemented 2026-08-25. Working notes; `agents/docs-style.md` does not apply here and does apply to `docs/data-stage.md`, which is the same feature written for a mod author.

FkLua compiles a mod's CONTROL stage from a guest. Its SETTINGS and DATA stages used to be hand-written Lua carried past the packager by `fklua mod --include`. This round makes a mod's Go or Rust run at those stages too, so that "the mod's brain is a compiled guest" stops having an exception.

The driver is BetterBeltBalancer, whose whole `mod-data/` tree is Lua and which has ruled that all of it is purged. So the bar was not "new logic in Go beside the old Lua"; it was that a real mod's entire data stage becomes Go, and that a sixteen-mod test estate's observer mods can follow.

---

## What was measured

Everything here was run against the **installed Factorio 2.0.77** (build 84539, mac-arm64, Steam, Space Age + quality + elevated-rails), headless, with a private `write-data` via `-c`, on 2026-08-25. Data-stage mechanics are identical on 2.0 and 2.1 -- the stage sequence, the globals, `data:extend`, `--dump-data` -- so 2.0.77 is a valid host for all of it. The golden dump hash is per engine and per mod set and says so.

### The stage environment, probed rather than quoted

Lua **5.2** at every stage.

| | settings | data / data-updates / data-final-fixes |
|---|---|---|
| `data`, `data.raw`, `data.extend` | table / table / function | same |
| `data.raw` type count | **0** (empty) | 224 at data, **251** at updates and final-fixes |
| `settings` | **nil** | table; `settings.startup` table, `.global` and `.player` **nil** |
| `mods` | table, `base=2.0.77` + every mod | same |
| `feature_flags` | table, 7 flags | same |
| `util` (global) | **nil**, but `require("util")` works | table (base sets it) |
| `log`, `require`, `load`, `loadstring` | function | function |
| `string.pack` / `unpack` / `packsize` | function (round-trip verified) | function |
| `bit32`, `debug`, `serpent`, `defines` | table | table |
| `helpers` | **userdata** | userdata |
| `os`, `io`, `coroutine` | **nil** | nil |
| `script`, `game`, `prototypes` | nil | nil |
| `package.path` / `.preload` / `.searchers` | **nil** (only `package.loaded`, 3 entries) | same |

Two rows are what the whole feature stands on and neither is guessable: **`bit32` and `string.pack` are present at both stages**, which is what a generated FkLua chunk needs; and `require` of a package-root file from a subdirectory works at every stage, which is what a mod's own `prototypes/` tree relies on.

**A real mod's control module loads and RUNS at every stage.** BBB's shipped `fk_module.lua` (3,136,956 B), copied into a scratch mod and required from `settings.lua`, `data.lua` and `data-final-fixes.lua`, gave `REQUIRE OK` / `BUILD OK` / `INITIALIZE true` at all three, demanding nothing those stages do not have -- no `game`, no `script`, no `storage`, no `defines`. `wrapChunk`'s FACTORY SHAPE is what makes that work: `require` returns a function, the chunk reads its imports from `...`, so instantiation is entirely under the caller's control.

**`fk_abi.lua` loads cleanly at both stages** with `read_value`, `write_value`, `read_dyn`, `write_dyn`, `read_struct`, `write_struct` intact, and `bind_globals(_G)` succeeds with no `game` present. That is what removed most of the marshalling work this round looked like it needed.

### The stage Lua states, and what `require` caches

A marker file incrementing a global, required from each stage:

```
SETTINGS    marker EXECUTED, global=1   package.loaded[marker]=false
DATA        marker EXECUTED, global=1   package.loaded[marker]=false
DATAUPDATES marker EXECUTED, global=2   package.loaded[marker]=false
FINALFIXES  marker EXECUTED, global=3   package.loaded[marker]=false
```

- **Settings is its own Lua state** (the global resets to 1 at data).
- **data, data-updates and data-final-fixes share ONE state** (1 -> 2 -> 3).
- **`require` re-executes the file at every stage.** Factorio's `require` is not `package.loaded`-backed under the plain name, and nothing carries across a stage boundary.

That last line is the whole of D1's cost model, and it is also why a data guest is instantiated FRESH per stage and keeps no state between them.

### Parse cost, interleaved against a no-module control

Six reps each, arms interleaved within every rep so session drift scales the group together. `--create` wall clock, medians.

| arm | median | delta |
|---|--:|--:|
| nothing | 1.675 s | -- |
| **306 KB module required at all four data-family stages** | **1.670 s** | **not separable from the control** |
| **3.1 MB module required at all four data-family stages** | **1.825 s** | **+150 ms, cleanly separated** |

**Read the middle row as a bound, not as a zero.** A rough model that fits both this and a separate single-parse isolation is **~5 ms fixed per `require` plus ~14.5 ns per byte**, which predicts ~38 ms for four parses of 306 KB -- at the edge of this harness's resolution. What the reps support is that the 306 KB arm is not separable from the control and the 3.1 MB arm plainly is; a defensible upper bound for a data guest across all four stages is ~40 ms against a control guest's measured 150.

### As built: module sizes through the real pipeline

`guest/{go,rust}/examples/datastage`, which reaches all seven of the original imports (`raise` cannot appear in a happy-path example -- it ends the stage -- and is pinned by the shim's raising-cases test instead). Re-taken 2026-09-08 with the fklua that carries the size round of 2026-09-07 (the dirty-page barrier gate, the store's opener-line arm and the minimal-width data-segment escapes) against the fklua of the commit before it, on ONE build of each wasm:

```sh
(cd guest/go && tinygo build -target=wasm-unknown -scheduler=none -gc=leaking -opt=2 -o W ./examples/datastage)
(cd guest/rust && cargo build --release --target wasm32-unknown-unknown -p datastage)
bin/fklua mod --data-module W --name fk-asbuilt --version 0.1.0 --author Techrocket9 --factorio-version 2.0 -o DIR
wc -c DIR/fk-asbuilt_0.1.0/fk_data_module.lua   # the compile body plus its 259-byte factory wrapper
```

| | generated Lua, before the size round | after |
|---|--:|--:|
| the Go data guest | 559,087 B | **488,676 B** (-12.6%) |
| the Rust data guest | 605,869 B | **520,127 B** (-14.2%) |
| `fk_data.lua` (the shim, verbatim) | 28,169 B | 28,169 B |
| BBB's control guest, for scale (2026-08-25, not re-taken) | 3,136,956 B | -- |

No relay fires on either: the widest span is 200,210 B (31% of the limit) in the Go guest's `onData` and 71,894 B (11%) in the Rust guest's `fk_data`, with the longest block 4,668 B in `fkdata.writeDyn` and 3,794 B in fkdata's `hex`, block room 99% in both. The Rust module is still the larger Lua, which is the usual shape here: rustc emits fewer, larger functions. There is no wasm column any more, for the reason the data-stage section of `CLAUDE.md` gives: a wasm size moves with the length of the checkout's path and with whether the build carries debug info, so it is not a number two machines can compare. The figures this table carried from 2026-08-25 (496,361 and 535,311 B of Lua beside 24,106 B of shim) were of an older example pair and an older shim -- the settings->data round trip of 2026-08-30, the guest's own `raise` of 2026-08-31 and the `keys` loop of 2026-09-07 all landed after them -- so they are not a before column for this round and are not kept beside numbers they cannot be compared with.

### `--dump-data` is the acceptance gate

```sh
factorio -c "$USERDIR/config/config.ini" --mod-directory "$MODS" --dump-data
```

Exit 0 in **2.4 s**, writing `script-output/data-raw-dump.json` (27.8 MB, pretty-printed) and `mod-settings-dump.json`. It stops after the data stage, so it never runs `control.lua` -- a pure data-stage instrument.

| property | measured |
|---|---|
| **byte-identical across two runs** | yes |
| **key order is insertion-dependent** | **yes.** Two mods differing only in `data:extend` order produce dumps that `cmp` reports differing at char 1,458,907 |
| `jq -S` normalisation removes that difference | **yes, byte-identical after** |
| `jq -S` preserves a real field-value change | **yes** (`stack_size` 1 -> 42 survives normalisation) |
| the engine's own `Prototype list checksum` | **order-insensitive** (1401208605 for both orders) **but blind to field values** -- unchanged when `stack_size` went 1 -> 42 |

**So the gate is `jq -S . data-raw-dump.json` hashed, and the engine checksum is a cheap smoke test only.** The checksum is over the prototype LIST, exactly as its name says. Quoting it as an equivalence proof would be a gate that cannot fail on the defect class this feature is most likely to produce.

### The sizes that decided the clone question

Compact JSON bytes and scalar leaves, from a real dump of BBB's own data stage:

| prototype | base original | BBB's clone after strip+blank |
|---|--:|--:|
| `linked-belt` | 4,129 B / 160 leaves | 1,846 B / 78 |
| `express-transport-belt` | 12,036 B / 515 | 9,881 B / 436 |
| `express-splitter` | 13,614 B / 578 | 9,505 B / 423 |
| `lane-splitter` | 5,504 B / 211 | 1,394 B / 62 |
| **total** | **35,283 B / 1,464** | **22,626 B / 999** |

### What the engine enforces, measured

**Everything above measures what the data stage DOES. This measures what it REFUSES**, which is the half a library emitting prototypes actually needs and which nothing here recorded until 2026-09-07. Run on **Factorio 2.0.77 (build 84539, mac-arm64, steam)**, `base` alone (space-age, quality and elevated-rails disabled in `mod-list.json`, verified from the run logs' `Loading mod` lines: `core 0.0.0`, `base 2.0.77`, `fkdataprobe 0.0.1`, nothing else), one engine run per case:

```sh
FACTORIO_USERDIR=/tmp/fkdataprobe ./scripts/run-dataprobe.sh
# 41 cases, 30 s wall for the full set; each case is
#   factorio -c CFG --mod-directory MODS --dump-data
```

`testdata/dataprobe/` is the probe: a bare-Lua mod skeleton, a `prelude.lua` of three prototype builders, one case file per fact, and `expected.txt` holding the outcome of every one. 41 cases. **The probe mod carries no wasm and no FkLua runtime on purpose** -- what is under test is the engine, and a compiler in the path would be a variable.

**FOUR OUTCOMES, AND THE FOURTH IS WHY THIS IS NOT THREE.** `loaded` is exit 0 with a dump and no `Error` line, `logged` is that same load carrying one, `refused` is a non-zero exit with no dump and a first `Error` line, and `aborted` is the same with the crash handler in it. A fluid amount the fixed-point conversion cannot hold does not refuse: it takes the process down through SIGABRT and a player gets a crash dialog. A probe folding that into `refused` would report the worst failure the data stage has as the ordinary one.

**AN `Error` LINE IS NOT BY ITSELF A REFUSAL**, which is the thing a classifier gets wrong. A stored setting value of the wrong type logs `Error StringSetting.cpp:71: ...` and the run still exits 0 and writes a dump. The exit code and the dump are read first; the message second.

**AND THE RUN DECIDES WHICH OUTCOME IT WAS, NOT THE EXPECTATION.** A load is `logged` whenever its log carries an `Error` line and `loaded` when it does not, and the classifier never sees what the case wanted. The first shape of this asked `if want = logged` and fell through to `got=loaded` otherwise, which reads as green forever: an engine that started writing an `Error` line in any of the cases this file calls `loaded` would have produced no signal at all. It now fails with the line printed. The other half of the same rule: `refused` and `aborted` both mean **no dump was written**, which expected.txt states and the classifier now checks rather than inferring from the exit code alone.

**THE THREE OUTCOMES SEPARATE ON THE ENGINE'S OWN CLOCK**, which is what the `engine` column in the table is for. Over the two runs this change reports (41 cases with the writer wired, 35 without it, 42 refusals + 30 loads + 4 aborts between them): every refusal **0.05-0.30 s**, every load **0.96-1.07 s** (the two `logged` cases are loads and sit inside that band), both aborts **1.55-1.61 s**. Nothing that loaded exceeded 1.07 s and no abort fell below 1.55 s, so the three bands do not touch and the outcome is legible before the log is read. Same command as above; 30 s wall for the 41 and 24 s for the 35. Bounds from two runs on one machine, so read them as the separation they show and not as a tolerance to assert on.

| Fact | Case | What the engine did |
|---|---|---|
| A localised string takes at most **20 parameters** | `locstring-params-20` / `-21` | 20 loads; 21: `Error while loading mod-setting prototype "fkdp-loc" (string-setting): Too many parameters for localised string: 21 > 20 (limit). in property tree at ROOT.string-setting.fkdp-loc.localised_description` |
| ...and nests **19 tables** deep | `locstring-nest-19` / `-20` | 19 loads; 20: `Too deep recursion for localised string: 21 > 20 (limit).` **The engine's own counter reads one higher than the table count**, so its "21" is 20 tables |
| The two limits do not add up, so a long description NESTS | `locstring-nested-groups` | 19 parameters plus a nested group of 20 loads |
| BOTH limits are the same at the DATA stage | `locstring-data-params-21`, `locstring-data-nest-20` | `Error while loading item prototype "fkdp-loc-item" (item): Too many parameters for localised string: 21 > 20 (limit).` and `Error while loading item prototype "fkdp-loc-item" (item): Too deep recursion for localised string: 21 > 20 (limit).` Same sentences the settings stage gives, different prototype in front of them. **Both halves are measured here** because "the limit holds at the data stage too" was written down when only the parameter half had a data-stage case, and a claim about the nesting limit resting on a measurement of the parameter limit is an inference wearing a measurement's clothes |
| A prototype name is `A-Z a-z 0-9 _ -` and nothing else | `name-dot`, `-space`, `-colon`, `-comma`, `-slash`, `-star`, `-bracket`, `-nonascii` | each: `Error while loading item prototype "<name>" (item): Invalid prototype name. Only characters A-Z a-z 0-9 _- are allowed.` |
| A prototype name is at most **200** characters | `name-len-200` / `-201` | 200 loads; 201: `Name field is too large. Max allowed size is: 200.` |
| An item ingredient amount is a **u16 above zero** | `item-amount-0`, `-65535`, `-65536` | 0: `Item ingredient can't have count of 0.`; 65535 loads; 65536: `Value (65536) outside of range. The data type allows values from 0 to 65535 in property tree at ROOT.recipe.fkdp-r.ingredients[0].amount` |
| One item may not appear twice in a recipe | `duplicate-ingredient` | `Duplicate item ingredients are not allowed (iron-plate exists 2 or more times).` |
| A fluid amount must be above zero | `fluid-amount-0` | `amount must be larger than 0 in property tree at ROOT.recipe.fkdp-r.ingredients[0]` |
| A fluid needs a category that takes one | `fluid-in-crafting`, `fluid-in-crafting-with-fluid` | `crafting`: `Recipe is in 'crafting' category but has a non-item ingredient 'water' (fluid).`; `crafting-with-fluid` loads |
| **A fluid amount past 1.0715e301 ABORTS THE ENGINE** | `fluid-amount-1e301`, `-1e302`, `-1p0715e301`, `-1p0716e301` | 1e301 loads; 1e302 is `Error FixedPointNumber.hpp:31: double value not in range for fixed point number: inf`, then `Error CrashHandler.cpp:643: Received 6`, a full stack trace and `Unexpected error occurred.` **Exit 1**, and the engine's own clock reads **1.55-1.61 s** against 0.05-0.30 s for a refusal and 0.96-1.07 s for a load (the bands above): the crash handler's stack walk is the difference and is how the outcome is visible before the log is read. The artefact left behind is a zero-byte `.lock` in the user directory, which the OS releases with the process (measured: the very next run starts fine and removes it); the probe removes it anyway. **THE BOUNDARY IS BRACKETED RATHER THAN DERIVED**: 1.0715e301 loads and 1.0716e301 aborts, and `DBL_MAX / 2^24 = 1.0715086071862672e301` sits between them, so the fixed-point conversion scales by 2^24 and the wall is where that multiplication overflows a double to infinity. The arithmetic is the explanation; the two runs are the measurement |
| The settings stage sees an **empty `data.raw`** | `settings-data-raw-empty` | type count 0, `data.raw.item` and `data.raw.recipe` nil. Same fact the stage-environment table above records; this is its re-measurable form, and it is why no setting can offer a picker over the game's items |
| A setting PROTOTYPE is not in `data.raw` at the data stage | `setting-proto-absent`, `setting-proto-index` | `data.raw["string-setting"]` is nil while `settings.startup["fkdp-text"].value` reads back; indexing into the nil is an ordinary Lua error, `Failed to load mod "fkdataprobe": __fkdataprobe__/data.lua:<line>: attempt to index field 'string-setting' (a nil value)` (the line number moves with `prelude.lua` and is the one part of it `expected.txt` does not pin). So anything needing to know what settings a mod declared carries the declarations itself |
| A research unit takes **tool items only** | `research-unit-item` | `Error while running setup for technology prototype "fkdp-t" (technology): Invalid research unit (iron-plate). Research unit(s) can only be tool type items at the moment.` |
| A fluid name in a unit fails EARLIER and differently | `research-unit-fluid` | `Error in assignID: item with name 'water' does not exist.` The name is resolved in the item namespace, so the fluid is not a wrong TYPE there, it is absent |
| A unit with no packs loads | `research-unit-empty` | `{count = 10, time = 5, ingredients = {}}` loads |
| A long declared default survives | `default-2401-chars` | a 2401-character `default_value` reads back at length 2401 at the data stage |
| **A stored text is not trimmed** | `stored-text-not-trimmed` | `"  3 iron-plate , 0.5 [fluid=water]  "` under `auto_trim = true` reads back verbatim, length 36, both space runs intact. `auto_trim` is a GUI behaviour; a reader trims for itself |
| A **wrong-typed** stored value resets to the default | `stored-wrong-type-double`, `-bool` | both: `Error StringSetting.cpp:71: Failed to load mod mod setting (fkdp-text): Value must be a string in property tree at ROOT.startup.fkdp-text.value.` and then **exit 0 with a dump**, the value read back as the default |
| A stored number **outside the range resets**, it does not clamp | `stored-number-above-max`, `-below-min` | 70000 above `maximum_value = 65535` reads back as the default 1; 0.1 below `minimum_value = 0.5` reads back as the default 1. **Silently**: both are `loaded`, not `logged`, so unlike the wrong-typed case above there is no line for anything to notice, and a stage cannot tell a reset value from a chosen one |
| A stored dropdown value outside `allowed_values` resets | `stored-dropdown-unoffered` | `"bogus"` under `allowed_values = {"fast", "slow"}` reads back as the default `fast`, silently, same as the range cases |

**The six stored-value cases need a `mod-settings.dat` in the mod directory**, which is the only way to put a value in front of the settings stage headlessly. `write_settings_dat` in the script is the one place that encodes one, and it calls `fklua modsettings write --from FILE.json --out mod-settings.dat`; the JSON inputs are committed beside the cases and the `.dat` is built per run into the ignored `testdata/tmp/`. **The engine REWRITES the file after every run** with the values it settled on, which is why a case gets a freshly encoded one rather than the previous case's leftovers.

**THREE OF THE SIX NEEDED A WITNESS, and without it they were asserting nothing.** `stored-number-above-max`, `stored-number-below-min` and `stored-dropdown-unoffered` each measure that the stored value reads back as the setting's DEFAULT -- which is also exactly what a `mod-settings.dat` that was never written, never found or never parsed gives. Delete the stored value and the case still passes. So each of the three declares a second setting `fkdp-witness` (a string-setting defaulting to `absent`), stores `present` for it in the same `stored.json`, and its `data.lua` fails first if the witness does not read back `present`: *the stored settings file was not read at all, so this case measures nothing*. The other three carry their own witness already -- `stored-text-not-trimmed` asserts a value nothing else could produce, and the two wrong-typed cases are `logged` on a line the engine only writes when it has read the file.

**THE NINE INJECTED DEFECTS, each observed and reverted on 2026-09-07** against Factorio 2.0.77 (build 84539, mac-arm64, steam). A probe is a gate and a gate that cannot go red is worse than one nobody added, so every mechanism in the script has one: the outcome word, the message text, a `loaded` case's own Lua assertion, the orphan check, the stored file actually being read, the log directory, the classifier's independence from the expectation, and the no-dump half of a refusal.

| injected defect | what fired |
|---|---|
| `expected.txt`: `fluid-amount-1e302` moved from `aborted` to `refused` | `fluid-amount-1e302   refused  aborted   1.60s FAIL`, *got aborted FixedPointNumber.hpp:31: double value not in range for fixed point number: inf*. The classifier really does tell an abort from a refusal |
| `expected.txt`: `name-len-200` moved from `loaded` to `refused` | `name-len-200   refused  loaded   1.00s FAIL`, *got loaded* with no text. A load is a claim, not the absence of one |
| `expected.txt`: `item-amount-0` given a plausible-but-wrong message | `item-amount-0   refused  refused   0.20s FAIL`, *expected refused Item ingredient count must be greater than zero.* against *got refused ... Item ingredient can't have count of 0.* The outcome word still matched, so the text is what failed: the message is really compared |
| a `loaded` case's own Lua assertion inverted (`settings-data-raw-empty`, `stored-text-not-trimmed`) | both turn into refusals naming their own `error()`s: `Failed to load mod "fkdataprobe": __fkdataprobe__/settings.lua:40: data.raw is not empty at the settings stage: 0 types` and `... data.lua:39: auto_trim changed the stored text: [  3 iron-plate , 0.5 [fluid=water]  ]`. This is what makes `loaded` a claim rather than "the engine did not mind" |
| `expected.txt`: the line for a case deleted | *testdata/dataprobe/cases/locstring-data-nest-20.data.lua has no line in expected.txt, so it never runs*, exit 1 before any engine ran. A case file nobody expects anything of is the same silence as a gate that does not run |
| the witness value removed from `stored-number-above-max.stored.json` | `stored-number-above-max   loaded  refused   0.14s FAIL`, *fkdp-witness reads back as [absent], not [present]: the stored settings file was not read at all, so this case measures nothing*. Before the witness existed, deleting the stored value left the case GREEN |
| `rm -rf "$LOGS"` removed and a log naming `space-age` planted from a case that no longer exists | *FAIL: a bundled DLC loaded despite mod-list.json disabling it: Loading mod space-age 2.0.77*, exit 1. With the line restored and the same log planted, the run is clean and exits 0: the mod-set assertion reads `$LOGS/*.log`, so a stale log is evidence about a run that is not this one |
| a `loaded` case given a wrong-typed stored value (`default-2401-chars`) | `default-2401-chars   loaded  logged   0.99s FAIL`, *got logged StringSetting.cpp:71: Failed to load mod mod setting (fkdp-text): Value must be a string ...*. Under the first classifier, which asked what the case WANTED, this passed |
| the per-case `rm -f "$DUMP"` removed, so a refusal runs with the previous case's dump still on disk | `locstring-params-21   refused  dump written   0.06s FAIL`, *got dump written exit 1 and a dump at script-output/data-raw-dump.json anyway; refused and aborted both mean no dump*. `expected.txt` says a refusal leaves no dump and now the classifier checks it rather than trusting the exit code |

---

## Decisions

### D1 -- TWO wasm modules, ONE Go module

**A separate data-stage guest, compiled separately, packaged beside the control guest. The two live as two `main` packages inside the single existing `guest/go` module, not as a second Go module and not behind build tags.**

The measurement decides the first half. Under one module the control guest is parsed and instantiated at every data-family stage it hooks -- up to four times -- and a real mod's guest costs **+150 ms per game load** for parsing it does not need. Under two modules a data guest's cost across all four stages is not separable from a no-module control. That 150 ms is paid on every load, every settings change, every `--dump-data` and every multiplayer join.

Three architectural reasons stand behind the number and each would be sufficient alone.

- **The control guest's `_initialize` runs its package initialisers, and a real mod's initialisers call the API.** BBB's happened to survive stub imports in the probe, but a guest that reads `prototypes.entity` from `init()` would reach a handle table whose globals are all nil. That failure is silent and lands at data-stage load time, far from its cause.
- **Everything the control module carries is meaningless here.** `--persist`, the GC pacing surface, the API pin stamp, the arena bracket, `fk_api_gen.lua`'s member table. A data guest wants `--persist=none` and `-gc=leaking`: it runs once and dies with the Lua state.
- **The member-table pruning story is per module.** A data guest calls zero runtime API. Sharing the control guest's identity would attach a member table it never touches and a pin stamp `attachAPI` would then check.

**One Go module, two main packages** is the second half. `//go:wasmimport` needs `GOARCH=wasm` for both guests, so they belong in the same module by construction; `fklua lock` hashes exactly `guest/go/fkapi/fkapi.go`, one tree, one lock; and a mod's data stage and control stage share real logic (a version branch read by both), so a sibling package both mains import is the shape that retires the two-Lua-states problem outright.

Build tags were refused: they produce one binary that is two programs, which means the wrong `-gc`/`-target` flags for one of them and a `go vet` that only ever sees one arm.

**The data guest must not import `fkapi`, and it is enforced rather than advised.** `CheckDataModule` refuses a data module that imports any host module but `fkdata` and `env`, and one that exports `fk_api_pin_*`. The import check is the direct one and is also the honest report of a harder failure underneath: `fk_data.lua` binds those two and nothing else, so any other import is UNBOUND at instantiation. The pin-stamp check is the one that survives dead-code elimination -- it is a `//go:wasmexport`, so it is a root by definition, and a guest that imports `fkapi` carries it whether or not it calls a member.

**And it must not carry a COLLECTOR, which is the third property `CheckDataModule` enforces.** `factorio.CollectorSurface()` -- `fk_gc_step`, `fk_gc_dirty_base`, `fk_gc_dirty_cap` -- is a PRECONDITION for a control guest and a REFUSAL here, because the same three exports mean the opposite thing at a stage that has no tick to pace a collection from and no state to survive. **Any ONE of the three is enough**, since control.lua binds all three or none. It is easy to reach by accident in both languages and needs no typo in Rust: cargo's v2 resolver unifies `--features fk/fkgc` across every package built in one invocation, so a workspace-wide build of a collected control guest carries the data crate with it; the Go form is `-gc=custom` plus an fkgc import left in a data guest copied from a control one. Filed by WormholeBelts (FKLUA-GAPS item 5). Measured on this repo's own example, the same source both ways: **599,178 bytes of generated Lua against 676,282, +12.9%** (a delta of 77,104), both packaged with exit 0 and no line saying so before this check existed. The measurement is ENGINE-FREE and re-runnable: `cargo build --release --target wasm32-unknown-unknown -p datastage` with and without `--features fk/fkgc`, then `fklua compile --persist=none --gc=leaking` on each build, which is the flag set `fklua mod` emits a data module with. Read the size off `compile` rather than off `mod`, because the collected arm is now refused by this very check; on the clean arm the two agree to the byte. **The wasm sizes are deliberately not quoted anywhere** -- `debug = "line-tables-only"` embeds the absolute build path, so they move with the length of the checkout's path and are not a fact about the build. The share is guest-dependent (the filing mod measured +3.1% on its own), so the message says "several percent" and cites the example for the figure. It is also not purely dead code: the Rust feature swaps `fk`'s single `#[global_allocator]` and Go's `-gc=custom` routes allocation through fkgc, so the stage runs under a heavier allocator it has no use for, behind a collector nothing can pace. The message is the two-sided shape the `--gc` refusals use and names both remedies by language. The `--report` kind stays `data_module`.

### D2 -- the host ABI

**Eight imports under a new module name `fkdata`, plus the existing `env.fk_log` and `env.fk_print`** (seven at the feature's shipping; `raise` is the 2026-08-31 addition, below). Every argument is a pointer to one tier-2 dynamic value, which is the shape `fk.subscribe(id, filterp, mask)` and `fk.remote_call(callp, retp)` already have.

```
fkdata.stage()            -> u32      1 settings, 2 data, 3 data-updates, 4 data-final-fixes
fkdata.get(pathp, retp)   -> status   read data.raw at a path into one tier-2 slot
fkdata.set(pathp, valp)   -> status   write; valp == 0 means nil, i.e. delete
fkdata.extend(valp)       -> status   data:extend(array of prototypes)
fkdata.clone(pathp, dstp) -> status   deep-copy one data.raw entry to another name
fkdata.keys(pathp, retp)  -> status   the keys at a path, SORTED
fkdata.env(which, retp)   -> status   1 mods, 2 feature_flags, 3 settings.startup,
                                      4 the mod's own name, 5 defines.prototypes
fkdata.raise(ptr, len)    -> never    the GUEST'S OWN failure, stage-prefixed
```

**env(4) is the one arm whose answer comes from the PACKAGER rather than the engine.** The data-stage environment has no "current mod" anywhere -- `mods` is a flat all-mods dictionary with no self marker, `script.mod_name` is runtime-only -- so `fklua mod` writes the manifest's name into the generated stage file's `run(stage, name)` call and the shim hands it back. What it is for is NAMESPACING: settings and prototypes are global namespaces, and a same-type setting-name collision between two mods is silent last-writer-wins (measured, 2.1.17: two probe mods declaring one `bool-setting` name loaded with exit 0 and the second mod's `default_value` and `order` won), so a library that generates either derives its prefix from `ModName()`/`mod_name()` instead of taking it as a parameter that can drift. A stage file written by an older fklua passes no name and the arm answers nil; the shim and the stage files ship together, so the skew cannot actually occur, and the leniency is there so "cannot happen" does not become a load failure if it ever does. *Enforced by `TestTheModNameReachesTheGuestThroughEnv` and `TestAnAbsentModNameReadsAsNil` on the shim, the `run(%d, %q)` pins in the stage-file tests, and the `mod name is fkd-example` log line the end-to-end and mirror tests both require.*

**env(5) is `defines.prototypes` read live at the stage, not baked from a description.** It is present at both stages in a real Factorio (measured, 2.1.17: 65 base types, `defines.prototypes.item` holding 21 derived), it is what "every kind of item prototype" needs and `data.raw` alone cannot answer, and reading it live is what keeps this out of the pin axis entirely -- the alternative was baking it from `prototype-api.json`, a description `api/<version>/` does not even carry. The engine's shape is `base -> { derived -> 0 }` with the zeros carrying nothing, so the arm crosses `base -> SORTED ARRAY of names`: an array because the dummy values would be noise, sorted by the shim because `write_sorted` orders dictionaries and deliberately not arrays. Absent `defines` reads as an empty map rather than raising, env(3)'s own settings-stage answer. Guest surface: `DerivedTypes(base)`/`derived_types` and the inversion `BaseType(derived)`/`base_type`, both off one cached read. *Enforced by `TestDefinesPrototypesCrossSortedAsArrays` (both levels' order pinned) and `TestAbsentDefinesReadsAsAnEmptyMap`, plus the `transport-belt is an entity` log line the end-to-end and mirror tests require.*

A **path** is a tier-2 array of strings and numbers rooted at `data.raw`: `["technology","logistics","unit","count"]`, `["transport-belt","my-belt","collision_box",1,1]`. `clone`'s `dstp` is a path too, so cloning across types needs no second primitive.

**Not one generic import.** `fk.call` is one import because it fronts a 4,259-member table whose ids shift per Factorio version, so a removed member has to degrade to a status rather than break instantiation. `data.raw` is a plain Lua table with no version-skew surface and no id space, so that argument does not transfer. Eight purposeful imports is the same order as `fk`'s own and each one is greppable.

**Paths, not handles.** A handle space into data-stage tables would mirror the LuaObject handle table and make deep repeated access cheap. Refused: the data stage is a one-shot batch making order-hundreds of calls, not a steady state, and a handle space is lifetime state a transient stage does not need. The number that reopens this is a port making tens of thousands of `set` calls in one stage; BBB's is about forty.

**Errors RAISE, they do not return a status, and that is a deliberate deviation from the control ABI.** The three reasons `fk_abi.lua` never raises do not apply here: a data-stage failure has no lockstep simulation to keep consistent, the guest's state is discarded at the end of the stage anyway, and stopping the load loudly is Factorio's own convention and what a mod author wants at load time. So `fk_data.lua` raises with the STAGE NAME and the OFFENDING PATH in the message.

**And the convention has a GUEST half since 2026-08-31: `fkdata.raise(ptr, len)`.** FkRecipes' dogfood report was the ask: a validating guest -- a cycle detector, a presence ladder -- had no way to put its own diagnostic where the player looks, because a guest panic surfaces as `fklua trap: unreachable` with the real message surviving only as a log line above it. `raise` routes the guest's message through the same `fail()` every host-detected failure uses, so it arrives verbatim with the stage prefixed, and the call never returns. Raw `(ptr, len)` rather than tier 2, deliberately: it is `fk_log`'s shape, allocates nothing and decodes nothing, and a raise path that could itself fail on an allocation would be a diagnostic that dies of the disease it reports. `Raise(msg)` in Go (documented as not returning, with a hard stop behind it), `raise(msg) -> !` in Rust. *Pinned by the "the guest's own raise" case of `TestAFailureRaisesNamingTheStageAndThePath`, red-proven against the seven-import shim.* **And the adoption found the half the doc comment did not say (2026-09-01).** "The stage name is prefixed" named the fact and not the text, so FkRecipes, whose messages already carried a stage, read `fklua: at the data stage, fkrecipes: at the data stage, two technologies share the name hardened-tips` in the player's game with nothing failing. The contract is now spelled where a library author reads it: the Go and Rust doc comments, the shim header, `docs/data-stage.md` and the `init --library --data` scaffold all state that the message lands verbatim behind `fklua: at the <stage> stage, ` and therefore carries no stage of its own, and each shows the resulting line. Two guards hold it: the raise case of `TestAFailureRaisesNamingTheStageAndThePath` pins the EXACT line rather than two substrings (red-proven by changing `fail()`'s separator), and `TestEveryStatementOfTheRaisePrefixIsTheShimsOwn` in `cmd/fklua` reads the prefix out of `fail()` and requires every statement of it in code comments, docs and scaffold to match, so the five quotations cannot drift from the one that runs.

**EVERY STRING CROSSES BYTE-EXACT, IN EITHER DIRECTION, AND NEITHER GUEST LIBRARY REWRITES ONE (2026-09-07).** A Lua string is an arbitrary byte sequence; the tier-2 wire is `fk_abi.lua`'s own codec and `fk_str`/`fk_wstr` are byte-exact by construction; and the control ABI already settled the same question for the generated bindings with `LuaStr`. What was not settled was the guest side, where the two libraries disagreed: Go's `readDyn` built its string from the raw bytes (a Go `string` IS a byte string) and Rust's `read_dyn` used `String::from_utf8_lossy`, which replaces every byte outside UTF-8 with U+FFFD and CHANGES THE LENGTH while it does it. Reported by FkRecipes, which measured on 2.0.77 that invalid UTF-8 and control characters survive `mod-settings.dat` and reach the stage unchanged (a NUL truncates the stored value inside the engine, which is the engine's behaviour and not this ABI's), so a stored setting value is where a guest meets one for real.

So `V::Str` holds a `LuaStr` in Rust -- fkdata's own, mirrored from fkapi's, because a data module that imports `fkapi` is refused at package time. `V::bytes() -> &[u8]` is the accessor that cannot fail and is the byte-exact twin of Go's `V.String()`; `V::string()` is now `Option<&str>`, the CHECKED conversion, and the type change is deliberate so every consumer meets the decision at compile time. `str_` keeps its meaning, `bytes_(&[u8])` is the general constructor, `keys()` hands back `Vec<LuaStr>`, `at` is generic over `K: AsRef<[u8]>` so a key the engine wrote can be SPELLED and not only compared, and since 2026-09-08 `P::B(&[u8])` is the path element that carries one back IN: the whole-diff review found `P` had only `S(&str)` and `N(f64)`, so a name `keys()` handed back could be read and never reached, and the fixture's `keys` arm now feeds each name back through `get` in both languages (the `roundtrip` lines). Go needed no representation change, only the doc comments saying which strings are bytes and that `utf8.ValidString` is the consumer's check.

**Two alternatives rejected, the first by a measurement.** *Lossy on both sides* does not even agree with itself: Go's `strings.ToValidUTF8` collapses a run of invalid bytes into ONE replacement where Rust's `from_utf8_lossy` substitutes per maximal subpart, so the 256-byte corpus reads **131 bytes with one `efbfbd` against 512 with 128** (both injected and measured). *A refusal at the ABI* would stop a Go guest that is merely copying a value it never inspects, for the sake of a Rust type's invariant. The ONE place the Rust surface still refuses is the handful of conveniences over names the ENGINE constrains -- `mods`, `mod_version`, `mod_name`, `feature_flags`, `derived_types`, `base_type` -- which keep `String` and route a non-UTF-8 value through fkdata's own `raise`, naming the surface and printing the bytes in hex. Detail and the full reasoning: [`agents/abi.md`](abi.md), "...and the same question at the data stage".

The status return carries exactly one thing: **`get` of a missing key returns ABSENT (1) rather than raising**, because "is this prototype already defined" is a normal question -- it is what a mod adopting an uninstalled neighbour's entities asks on every load. `keys` of a missing path answers the same way with an empty array.

### D-clone -- a host-side CLONE primitive, not whole-prototype marshalling

**`fkdata.clone` plus targeted patches. Reading a whole prototype into the guest, modifying it and extending it back is refused.**

1. **Fidelity by construction, which is not a cost argument.** BBB's four clones carry **999 scalar leaves after stripping**, every one of them base's own bytes deep-copied by the engine. Marshalling the prototype through the guest means reading 1,464 leaves in and re-serialising 999 out, so any field tier 2 cannot express, any float that does not round-trip through an f64, and any key the guest's value model quietly drops **silently changes the prototype and the mod still loads**.
2. **It is the same operation, so the port is a transliteration.** A hand-written data stage's `clone()` IS `util.table.deepcopy(data.raw[t][base])`. A host primitive is that call made on the guest's instruction. Ports that transliterate pass their gate on the first run; ports that reimplement do not.
3. **Cost.** `clone` plus patches crosses order 150 leaves for the whole of a real mod's hidden-prototype file. Whole-prototype marshalling crosses ~2,500, per load, per stage, plus a guest-side value tree of that size. (The 150-vs-2500 is arithmetic from the measured leaf counts; the per-leaf tier-2 microseconds are DERIVED from `agents/abi.md` and are not measured here.)

The corollary is that `set` must reach **arbitrary depth** and must express nil, and both are in the signature.

**One implementation note the design did not anticipate.** `clone` requires `util` LAZILY, inside the primitive, because `require("util")` assigns globals as a side effect and a guest that never clones should not provoke that -- particularly at the settings stage, where `util` is not a global at all.

### D3 -- packaging

Generated files, each gated on the data module actually having the export:

| file | when |
|---|---|
| `fk_data.lua` | a data module is declared. Verbatim, like `fk_abi.lua` |
| `fk_data_module.lua` | a data module is declared. The wrapped data chunk |
| `settings.lua` | the data module exports `fk_settings`, or `[stages] settings` is declared |
| `data.lua` | ...`fk_data` |
| `data-updates.lua` | ...`fk_data_updates` |
| `data-final-fixes.lua` | ...`fk_data_final_fixes` |

Feature-detection per hook is the same discipline `control.lua` already applies to `fk_on_tick` and the collector triple, and it matters: a mod with only a data stage must not get an empty `settings.lua`. The hook list is `factorio.StageHooks`, mirrored against `fk_data.lua` in BOTH directions -- which is the drift `factorio.Hooks` actually had for two milestones.

**Declared by a flag with a manifest default**, the shape every other setting here has:

```toml
[fklua]
data_module = "dist/bbbdata.wasm"      # --data-module IN.wasm overrides
```

**Back-compat is absolute and testable.** With no `data_module` and no `[stages]`, `Files()` returns exactly today's five entries. `TestAProjectWithNoDataModuleIsByteIdentical` is the gate.

**THE CONTROL MODULE IS OPTIONAL WHEN THERE IS A DATA MODULE**, and the gate is `Package.Chunk == ""` -- the same "empty means no guest" reading `DataChunk` has, so the two stages are symmetric rather than one being the trunk and the other a branch. A data-stage-only mod ships `info.json`, `fk_abi.lua`, `fk_data.lua`, `fk_data_module.lua`, the stage files and the included tree; the three that leave are `control.lua`, `fk_module.lua` and `fk_api_gen.lua`, which are the three that describe a running program. **`fk_abi.lua` IS NOT ONE OF THEM**, and the obvious reading of "drop the control stage's files" drops it: `fk_data.lua` opens with `require("fk_abi")` for the tier-2 codec, so a package without it is a mod that will not load, with a message about a Lua module rather than about anything fklua did. `TestTheDataStageShimRequiresTheABI` asserts it against the SHIM's own source rather than against a memorised list, and fails rather than skipping if the require ever goes.

Two things this obliged that are not the file list. `attachAPI` must not be reached, or a data-only package would demand an `fk_api_pin_` export from a module that by design carries none -- the same rule `CheckDataModule` enforces from the other side. And `--persist`, `--gc` and `--fuel` are REFUSED rather than ignored when there is no control module, because each names a property of a control guest's compilation and a data module is `--persist=none` / `-gc=leaking` whatever is asked for. **The typed flag, never the manifest key**: `gcFromFlag` already exists to draw exactly that line, and a key is a statement about the mod its manifest describes, so refusing on the key would stop one checkout packaging a data-only stand-in beside a collected mod -- which is the case this shape was asked for. `--api` is deliberately NOT in the refused set: it names the description the project is built against, which stays true of a package that has nothing to apply it to.

Not taken: unlocking the optional positional on a declared `[stages]` chain as well. A chain with no `@guest` generates a list of requires a hand author writes directly, so `fklua mod` would be doing nothing a copy does not, and "no input module" stays the honest answer for a mod with no guest of either kind. Revisit with a real use case rather than for symmetry.

**The mid-migration collision, and the four options.** A mod's port lands in phases, and while it does, its included tree still carries `settings.lua` / `data.lua` / `data-final-fixes.lua` -- exactly the names this now generates, so `Files()`' collision check fires.

1. *Included file wins.* Refused: a mod whose guest never runs.
2. *Generated file wins.* Refused: a mod whose data stage is silently not the one the author wrote.
3. *Error, plus a second `stage_chain` mechanism.* Two mechanisms for one job.
4. **PICKED -- a declarative stage chain in the manifest.** The generated stage file is an ordered sequence of requires, one entry of which is the guest hook.

```toml
[stages]
data             = ["prototypes.entity", "@guest", "prototypes.sprite"]
data_final_fixes = ["@guest"]
```

`@guest` is the stage hook. An absent key with the hook exported means `["@guest"]`. An absent key with no hook means the file is not generated. A key naming `@guest` where the hook is not exported is an error at package time. A key with no `@guest` is a pure-Lua stage file, which is the far end of the ramp and also what a data-stage-only test mod wants. A key DECLARED as an empty list is not the same as an absent one -- it is a stage file with no requires -- so the map is read for presence, never for length.

The collision stays an error and the message names `[stages]` as the remedy, with the concrete edit in it.

**Every new manifest key gets a flag form** -- `--data-module`, `--stage data=a,@guest,b` -- and `--stage` overrides PER KEY, so naming one chain does not discard the other three. Not for symmetry: one checkout that packages several mods drives them from one Makefile with one manifest describing the shipped one and flags describing the rest.

### D4 -- determinism

The data stage runs per client from mods and settings, and a divergent prototype set is a **join refusal**, not a desync -- Factorio checksums the prototype list and refuses. So the stakes are lower than the control stage's. The rule is still enforced, because a join refusal nobody can reproduce is worse than a desync that fails loudly.

**Everything crosses SORTED, at every nesting level, and that is a deviation UPWARD from the design.** The design said `fkdata.keys` and `fkdata.env(1)` sort. Implementation found the rest of the hole: `fk_abi.lua`'s `write_dyn` writes a table's pairs in `pairs()` order, so a `get` of a nested dictionary would hand the guest an order that is a fact about how the mods happened to load. And it cannot be fixed on the guest side by sorting after the fact without giving up the wire's own meaning.

So `fk_data.lua` carries `write_sorted`, a recursive mirror of `write_dyn` whose only difference is that a dictionary's pairs come out in sorted key order at every level. Scalars delegate to `write_dyn`, which stays the single statement of the tag numbering and of how a string is written; only the two CONTAINER branches are restated, because those are the ones with an order in them. **A key that is neither a number nor a string RAISES**, because two table keys can only be ordered by their addresses and that is a per-run order.

Both guest libraries sort a map on the way OUT too, so what a guest sends is a function of what it meant rather than of the order it happened to build it in.

`Mods()` returns a SORTED SLICE rather than the `map[string]string` the design sketched, and that is the same rule one layer up: Go randomizes a map's iteration order by construction, so a guest enumerating one would produce a different prototype set on different clients. `ModVersion(name)` is the lookup.

**Extend order is the guest's and it is visible in the dump but not to the engine.** Measured both ways: two `data:extend` orders give byte-different dumps and an identical prototype checksum. That is not a determinism bug -- it is why the acceptance gate normalises.

### D5/D6 -- the guest libraries, both languages

Hand-written `guest/go/fkdata` and `guest/rust/fkdata`, in the spirit of `guest/go/fk` and `fkipc` rather than generated. **No generated per-prototype types**: a typed model over 251 prototype types is a whole generator project, the description that would drive it is `prototype-api.json` rather than `runtime-api.json`, and nothing in the acceptance set needs it.

**BOTH LANGUAGES IN ONE ROUND, mirror-tested**, and the reasoning is this repo's own history rather than symmetry. The Rust generator fell four milestones behind, every one of six gaps was found by a mod author rather than here, and one was the same defect in the same function the Go side had already fixed. The fix was not a resolution, it was a diff: `census.json` gained Rust rows so a feature added to one backend is visible in a committed file. **`fkdata` is hand-written, so `census.json` cannot see it at all** -- which makes a Go-only round strictly worse than the generated case that went wrong. The precedent is `fkipc`.

`TestBothDataGuestLibrariesMakeTheSameCalls` drives a Go data guest and a Rust data guest through one `fk_data.lua` against one stand-in `data` table and requires an identical interleaved call-and-effect transcript: every `data:extend` with its argument serialised canonically, every `deepcopy` the clone primitive makes, every log line, in order, and then the whole of `data.raw`.

**It found a real divergence on its first run**, and it is worth carrying: **Go's untyped constants are arbitrary-precision and Rust's `const f64` arithmetic is IEEE f64**. `0.3 + 0.104` folds to `0.40400000000000003` in Go and `0.40399999999999997` in Rust -- two different doubles, from two languages doing the arithmetic correctly. The example guests use a runtime `var`/`let` so the mirror measures the LIBRARIES; the difference did not reach the game here only because a sprite's `shift` is a float32 in the prototype and both narrow to the same f32. It WOULD reach the game for any field the engine keeps as a double.

**One TinyGo constraint found by building.** TinyGo refuses a `//go:wasmimport` function as a value (`cannot use an exported function as value`), so every import is wrapped in an ordinary Go function. A guest author never sees it.

### D7 -- the tests, and the six red proofs

Host-side unit, `internal/factorio`: the byte-identity gate, per-hook stage-file generation, the stage chain's order as a TEXT assertion, the collision message, the `StageHooks` <-> `fk_data.lua` mirror in both directions, and `CheckDataModule`.

Codec, under `bin/lua52f`: `fk_data.lua` driven against a real compiled linear memory with a stand-in guest, covering every tier-2 shape a prototype contains, sorted keys, sorted nested dictionaries, nil-as-delete, deep and cross-type clone, absent-is-not-an-error, the three env reads, and every raising case's message.

End to end, `internal/guest`: TinyGo (and cargo) build the example data guests, the emitter lowers them, the packager writes the mod, and `lua52f` runs the generated stage files against an engine-shaped stand-in.

**Byte exactness, `internal/guest`: `TestADataStageStringCrossesFkdataByteExact`.** A second example pair, `guest/{go,rust}/examples/databytes`, exists for it, because the datastage pair cannot reach the property: every string in it is a prototype name and ASCII by engine constraint, which is exactly why the defect survived. All 256 byte values, a short string carrying NUL (in the middle on the setting path and at both ends on the field path) and the empty string, IN through a stored startup setting (env(3)), through a prototype's string field (`get`) and through the sorted prototype NAMES at a type (`keys`), each of those names BACK IN as a path element (`roundtrip`, since 2026-09-08), OUT through `set` and `extend`, printed as `<len>:<hex>` by the guest and again by the HOST out of its own `data.raw`. The `keys` arm is there because a review made `keys` lossy again and nothing went red: every name the fixture enumerated was ASCII, so the enumerated type now carries names holding `0x80` and `0xff 0xfe`, fed in reversed so the shim's sort is what orders them. One derived expectation serves both languages, so the mirror property is stated by the same two assertions rather than by a third that could not fail on its own. Red proofs in the table below.

Host-side unit, **14 tests**: `guest/rust/fkdata/tests/bytes.rs` for the byte type and the value model, plus three in the crate itself for the refusal path -- private, and unreachable through any fixture, because the surfaces it guards are ASCII by engine constraint. `cargo test -p fkdata` could not build before this round -- the crate depended on `fk` unconditionally and `fk` names `core::arch::wasm32` -- so the dependency is target-gated the way `fkipc` gates `fkapi`. The WIRE is not in scope there and that is structural: it addresses linear memory with u32, which a host pointer does not survive. Nothing about a guest build changes; a guest crate depends on `fk` itself and every guest builds for wasm. `make test` and `ci.yml` run it beside `cargo test -p fkipc`.

In game: `scripts/run-datastage.sh`.

**The six red proofs, each injected, observed and reverted on 2026-08-25:**

| injected defect | what fired |
|---|---|
| `fkdata.extend` implemented as a no-op | the golden mismatched; the prototype list checksum moved 1808937236 -> 1127369195; **one** of the guest's prototypes survived in the dump, the one the clone primitive makes through the engine's own extend |
| `fkdata.clone` made a SHALLOW copy | **the engine refused to load**: *"next_upgrade target (fast-transport-belt) must have the same bounding box"* -- the nested `collision_box` patch landed in BASE's own belt -- and no dump was written at all. Host side: the end-to-end `SOURCE box=-0.4/-0.4/0.4/0.4` assertion, and `TestCloneIsDeepAndKeepsUntouchedLeaves` on `shared false` and `frames src 16` |
| `fkdata.keys` returns `pairs()` order | `TestKeysAreSortedNotPairsOrder`, with `keys` and `pairs` reported identical and unsorted |
| a stage hook export removed (`fk_data_final_fixes`) | no `data-final-fixes.lua` in the packaged mod, `item/fkd-token` ABSENT from the dump, golden mismatched. Host side: "the packaged mod has no data-final-fixes.lua" |
| `set` with a nil value implemented as "write false" | `TestSetWithNilDeletesRatherThanWritingFalse`: `minable false`, `next_upgrade false`, `nested.drop false` |
| the back-compat branch removed | `TestAProjectWithNoDataModuleIsByteIdentical`: nine files where a mod with no data module has always shipped five |

**The example guests carry a NESTED patch for the second of those**, and it is the reason it is there rather than in a test: every other patch in them is top-level, and a shallow clone survives all of those. `collision_box` is an array of two arrays, so `Set(..., "collision_box", 1, 1)` reaches two levels down through NUMERIC path elements -- which nothing else in the corpus exercises either.

**Ten more, for the byte-exactness contract, each injected, observed and reverted** (eight on 2026-09-07 and two on 2026-09-08; the line numbers are those of the transcript since the `roundtrip` arm, and every row carrying one was fired against that transcript on 2026-09-08):

| injected defect | what fired |
|---|---|
| the old `String::from_utf8_lossy` line restored in Rust's `read_dyn` | `TestADataStageStringCrossesFkdataByteExact`, rust line 1: `setting all 512:` against `256:`, with 128 `efbfbd` in the hex and the line 1055 characters against 543 |
| `strings.ToValidUTF8` added to Go's `readDyn` | the same test, go line 1: `setting all 131:` with ONE `efbfbd`. The two lossy readings are not the same wrong answer, which is the measurement that rejects "lossy on both sides" |
| Rust's `write_dyn` truncating a string at its first NUL | rust line 13: `ECHO all 0:` against `256:...`, with every LOG line still right -- which is what proves the OUT direction is asserted and not only the IN one |
| Rust's `keys()` made lossy | rust line 9: `LOG databytes: key 5:6b2defbfbd` against `3:6b2d80`. This is the injection that went unnoticed until the enumerated type carried names that are not ASCII |
| the same conversion added to Go's `Keys` loop | go line 9: the same two lines. A Go string is bytes, so there is no lossy line to RESTORE on that side; the injection has to be written, which is what makes the Go arm falsifiable |
| `encode_path`'s `P::B` arm routed through `from_utf8_lossy` | rust line 10: `LOG databytes: roundtrip ABSENT` against `roundtrip 3:6b2d80`: the name was read and could not be reached, which is the gap the review of 2026-09-08 found |
| `strings.ToValidUTF8` in Go's `encodePath` string arm | go line 10: the same two lines |
| `LuaStr::from(&[u8])` made lossy | `cargo test -p fkdata --no-fail-fast`: 8 of the 11 tests in `tests/bytes.rs`, `every_byte_value_survives_the_byte_type` at 512 against 256 among them, and `text_refuses_rather_than_rewriting` in the crate with them |
| `V::at`'s comparison routed through `as_str()` | `a_lookup_finds_a_key_that_is_not_utf8`: `left: None` against `right: Some("what the engine wrote")`, while `a_map_lookup_compares_bytes` stays green, which is why that case had to be added rather than widened |
| the `text()` refusal replaced by `to_string_lossy` | `text_refuses_rather_than_rewriting`: *test did not panic as expected* |

### The in-game gate

`scripts/run-datastage.sh`, 3 engine runs per language at 2.4 s per `--dump-data`, about 25 s for both languages. Seven assertions, in order of strength:

1. the normalised dumps match a committed golden -- **BOTH dumps, since 2026-08-30: `data-raw-dump.json` AND `mod-settings-dump.json`, for BOTH ROWS since 2026-09-07.** Setting prototypes live in the settings stage's own Lua state and never reach the data dump, so the data hash alone was green for a guest whose `fk_settings` hook silently did nothing -- the recorded "a gate that cannot fail" shape, met at the settings stage. A golden line carries two hashes and a row tag;
2. the **Go and Rust** guests produce the SAME dumps, on both rows -- two hand-written libraries drift and a census cannot see either;
3. two runs of the same guest produce the same dumps;
4. the FLIPPED dump DIFFERS from the default one;
5. each row logs the value it ran on by name: `startup fkd-enabled is true` on the default row and `is false` on the flipped one;
6. the `mod-settings.dat` the engine REWROTE after the flipped run still carries false, read back with `fklua modsettings read`;
7. the guest's own log lines are in EACH of the three runs, the flipped one included.

Plus the engine's `Prototype list checksum`, printed and **labelled as a smoke test only**, because it is measured blind to field values.

**TWO ROWS PER ENGINE SINCE 2026-09-07, AND THE SECOND ONE IS THE ONE NOTHING COULD MEASURE.** The gate ran on DECLARED settings only, so "the settings stage stores what a player chose and the data stage reads it back" was the one claim in this feature with no instrument on it: the mirror drives a stand-in, and a stand-in has no stored value to read. The FLIPPED row is the same mod with `testdata/datastage/flipped.json` written into the mod directory as `mod-settings.dat` by `fklua modsettings write` -- `fkd-enabled` false, which the settings stage stores, the data stage reads through env(3), and the marker technology's `enabled` field carries into the dump.

**Assertions 4, 5 and 6 exist because assertions 1 to 3 all pass on a settings file the engine never read.** A file that was not installed, one the engine ignored, or a writer that emitted the DECLARED value produces a second row identical to the first: two languages agreeing, two runs agreeing, and a golden holding two identical hashes that say nothing about a player's choice. Measured, all three red proofs of 2026-09-07 (below) fired assertions 4, 5, 6 and the flipped half of 1 together.

**Assertion 6 reads the engine's own bytes rather than ours.** The engine rewrites `mod-settings.dat` after the run with the values it settled on, and it does NOT keep everything: a number outside a setting's range and a dropdown value off its `allowed_values` list are both RESET to the default (measured downstream, FkRecipes on 2.0.77). So the file this script wrote is not evidence of what ran, and the file the engine wrote is. Measured on 2.0.77 on 2026-09-07: on the flipped row the rewrite is BYTE-IDENTICAL to what `fklua modsettings write` installed (`cmp`, 105 bytes, exit 0), and on a default row with no file at all the engine WRITES one of its own, 105 bytes, version 2.0.77.0 with a zero flag, holding `fkd-enabled` true. That default-row file is committed as `testdata/modsettings/engine-2.0.77.dat`, with `testdata/modsettings/PROVENANCE` beside it; it is the only thing in `internal/modsettings` that is not this repository comparing its encoder against its own decoder.

**THE WRITER IS FKLUA'S OWN AND THAT IS THE POINT, not a convenience.** The script already builds `bin/fklua` every run, so `fklua modsettings write` costs nothing; a second tool would be a second thing to build, a second implementation of the binary layout, and a second answer the day they disagreed. The command lives in the compiler rather than in a harness because every mod and every guest library on the channel then gets this row by writing its own JSON. `internal/modsettings` is the codec: `Encode`/`Decode` over the property tree, `ParseJSON` (a number typed by its spelling, key order the file's order, `comment` read and ignored, all three sections always written, and a key named twice refused wherever it sits -- `version` and `comment` as well as a section and a setting, because the later one wins silently at every level) and `RenderJSON`, the inverse assertion 6 reads with.

**`RenderJSON` REFUSES BYTES THAT ARE NOT UTF-8, and that refusal is the one whose absence looked like nothing.** The dat holds byte strings and the reader keeps them; `encoding/json` REPLACES each invalid byte with U+FFFD rather than failing, so a file holding one rendered, parsed back and re-encoded to a DIFFERENT file with exit 0 -- measured, 114 bytes in and 116 out on `caf\xe9 latte`. Both the setting NAME and the stored value are checked, a NUL is not the same thing (it is valid UTF-8, JSON writes `\u0000`, and the round trip closes on it), and the CLI's `read` surfaces the refusal with exit 1. Held by `TestRenderJSONRefusesBytesThatAreNotUTF8` on a dat built with `Encode` and read back with `Decode`, and by `TestRenderJSONKeepsAStringHoldingANul` beside it. **AND THE PARSE HALF HAS THE SAME REFUSAL SINCE 2026-09-08, on the DOCUMENT'S BYTES rather than on the token**, because the whole-diff review found `write` doing what `read` had been stopped from doing: `encoding/json` had read a JSON holding `x\x80y` to the end, handed back `x\ufffdy`, and 101 bytes went to disk with three the author never wrote, exit 0. The self-check (decode what was encoded) cannot see it, since the substitution happens before the encoder runs, and a `utf8.ValidString` on the decoded token cannot either, since U+FFFD is valid UTF-8. So `ParseJSON` checks the raw document first: `invalidUTF8At` for a byte that begins no sequence (a literal U+FFFD decodes as a THREE-byte RuneError and is kept, being what the author wrote), and `loneSurrogateAt` for a `\u` escape naming a surrogate half with no partner, which the decoder also turns into U+FFFD; both refuse naming the byte offset. `TestParseJSONRefusesWhatItDoesNotUnderstand` gains five cases and `TestParseJSONCarriesEveryStringJSONCanSay` is the other half: a literal U+FFFD, an escaped one, an escaped NUL, a surrogate PAIR and an escaped backslash in front of the letters `u0080` all reach the bytes unchanged, so the guard is "what JSON cannot carry" and not "anything unusual".

**The golden line records the MOD SET** as well as the engine, and a mismatch there reads as SKIP rather than as a broken mod: the dump is a function of every mod that ran, and Factorio's bundled DLC data loads whatever `--mod-directory` says, so a machine that owns different DLC produces a different dump for a mod that is perfectly fine.

**A golden line dies with the examples that produced it.** The 2026-08-30 example change (the settings->data round trip landing in the marker technology, plus the env(4)/env(5) lines) invalidated every earlier line at once; the file was re-taken from scratch on the engine then installed, and an engine with no line reads as "record it" rather than as a failure -- switch the Steam branch and run the script to add one. **An engine with ONE of its two rows is a FAILURE rather than a skip**, and that is the distinction the row tag forced: "record it" is right for an engine nobody has run, and a half-recorded golden would leave the other row silently unchecked, which is the shape this repo has now met four times.

**The three red proofs of the flipped row, each injected, observed and reverted on 2026-09-07** (`LANGS=go`, 2.0.77 build 84539):

| injected defect | what fired |
|---|---|
| `appendValue`'s bool arm made to write `true`, so the writer emits the DECLARED value | assertions 4, 5, 6 and the flipped golden, all four in one run; host side `TestDecodeReadsBackEverythingEncodeWrites` and `TestTheCommittedFlippedRowParsesAndReadsBack` |
| the `cp` that installs `mod-settings.dat` into the mod directory removed | the same four. The engine wrote its own file from the declared defaults, and `fklua modsettings read` printed `"fkd-enabled": true` under the failure |
| the golden's flipped data hash edited by one character (`6e2284d1` to `7e2284d1`) | the flipped golden alone: `FAIL: the flipped dumps do not match the golden for Factorio 2.0.77`, with the default row still ok, which is what says the two rows are compared separately |

**The codec's own red proofs, host side, each injected, observed and reverted on 2026-09-07:**

| injected defect | what fired |
|---|---|
| `renderDouble`'s `.0` suffix removed | `TestRenderJSONKeepsADoubleLookingLikeADouble` on TWO of its four spellings, `whole-double` and `negative-whole-double` ("setting 0 came back as a signed 64-bit number, want a double"); the int and the exponent form are unaffected BY DESIGN and are there to say so. Plus `TestRenderJSONRoundTripsThroughTheBytes`: "the render lost something: 613 bytes became 613", the same length and a different file |
| `Decode`'s trailing-bytes check made unreachable | the "bytes after the root node" refusal case, "it was accepted" |
| `Encode` made to write three of the four version u16 | seven tests, among them `TestDecodeReadsAHandAssembledFile` on the exact bytes and `TestAFileTheEngineWroteRoundTripsByteForByte` ("105 bytes in, 103 out") |
| both of `RenderJSON`'s UTF-8 guards removed | `TestRenderJSONRefusesBytesThatAreNotUTF8`, both cases: the rendering came back holding `caf\ufffd` where the file holds `caf\xe9`, with nothing said |
| the `version` and `comment` duplicate-key guards removed | three refusal cases at once, "it was accepted" for a `version` twice, a `version` twice with DIFFERENT numbers, and a `comment` twice |
| the two document checks removed from `ParseJSON` (2026-09-08) | five cases of `TestParseJSONRefusesWhatItDoesNotUnderstand`, "it was accepted" for a raw byte in a value, one in a name, a lone high surrogate, a lone low one and a high half followed by a non-surrogate escape; and the CLI case in `TestModSettingsRefusalsNameTheByteOrTheKey` |
| a map iteration injected into `ParseJSON`'s root assembly | `TestTwoParsesOfOneDocumentEncodeTheSameWay` at parse 8 of 33, 331 bytes both ways. `TestTheFlippedRowEncodesTheSameWayTwice` stayed GREEN under the same injection, which is why the three-section fixture exists: the committed flipped row is one section holding one setting, and an order of one cannot be lost |

**The script builds `bin/fklua` itself, every run.** `runtime/lua/fk_data.lua` is embedded in the binary, so a stale `bin/fklua` packages a stale shim -- and that cost a red proof in this round: a defect injected, reverted, and measured again against a binary nobody had rebuilt, which reported the reverted defect as still present. Identical output from a changed input is a bug in the harness until proven otherwise.

### The oracle's `pairs()` order varies BETWEEN RUNS

Found while writing the sorted-keys red proof, and it belongs in `agents/testing.md` as much as here: **`bin/lua52f` seeds Lua 5.2's string hash from the clock, so `pairs()` over string keys comes out in a different order on every invocation.** Six consecutive runs over one four-key table gave four different orders.

It changes nothing about the ABI, which sorts either way, and nothing about Factorio, whose data stage is insertion-ordered and whose `--dump-data` is byte-identical across runs. It changes everything about a host-side test that reasons about a fixture's iteration order: the first draft of `TestKeysAreSortedNotPairsOrder` used four belt names, passed one run, and tripped its own vacuity guard the next. It uses twelve keys now, so a chance sort is one in 12!.

---

## What is NOT in this round

- **Migrating a real mod's data stage.** That is a separate program in a separate repository, gated by the dump.
- ~~**`fklua init` scaffolding for a data guest.**~~ **DONE.** The condition was "once the shape has survived one real port", and it survived two, one per language: BetterBeltBalancer's `guest/go/data` (a second main package in the control guest's module, exactly D1's shape) and WormholeBelts' Rust data crate (its own cargo invocation, no feature, fkdata not fkapi). `fklua init NAME --data` writes it for EVERY declared language, plus the `data_module` key -- one key however many languages, taking the first in `lang` order with the other artifact named in a comment beside it, because a mod has one data stage. The Rust arm adds a third workspace member and `fkdata` + `fklog` to `[workspace.dependencies]`, and every printed cargo line names its package with `-p`: an unqualified `cargo build --features fk/fkgc` over a workspace that now contains a data crate is precisely the unification that CheckDataModule refuses. That is TWO cargo lines in a Rust-only project, and one beside a tinygo line in a two-language project whose key names Go, which is why the scaffolded Rust header states it as `-p` rather than as a line count. **AND THE PRINTED BLOCK IS NOW THE SCAFFOLDED ONE, character for character**: both render `initRecipeCommands`, so a `--data` project prints one three-line block per language and each block builds the data module `data_module` NAMES rather than the one that language produces. The two-language rule reached the scaffolded headers a round before the printed steps, and until it did, pasting the non-key block ended on `fklua mod: data module: open <path>: no such file or directory` -- an open error naming a wasm nothing in the block had built. The same data build therefore appears in BOTH blocks on purpose: each block is a complete recipe, and building it twice is a cached no-op where not building it is that error. Held by a structural check over both `lang` orders (hand-spelled command lines, no toolchain) and by an end-to-end one that RUNS each printed block with every wasm cleared first, so a block cannot pass on the other block's output. Without the flag the scaffold is byte-identical, gated by comparing a `--data` run against a plain one file by file. Filed by WormholeBelts (FKLUA-GAPS item 2).
- **Generated per-prototype Go/Rust types.**
- **A collector or `--persist` for the data guest.** It runs once and dies.
- **Multi-mod manifests.** A real design question, and not on the path. What was done instead is the one thing that keeps the door open: every new manifest key has a flag form.
- **`data-updates` as a distinct concern.** The hook exists and is generated; nothing exercises it beyond the packaging tests, because no example needs it.

---

## Sharing one config with the control stage — the channel, and the probe that proved it

**Two of Q5's three forms were closed before anybody wrote them down, which is why fklua-ports filed the item and three mods solved it independently.**

**Q5-a, a config known at AUTHORING time, is closed by the data stage being a guest.** The two modules are two `main` packages in ONE Go module, so a shared package is an ordinary import. The constraint that makes it work is the reason it is worth stating rather than assuming: `fklua mod` REFUSES a data module that imports `fkapi`, and a control guest cannot import `fkdata`, **so the shared package must import neither** — which is exactly what BetterBeltBalancer's `guest/go/obs/protos` says in its own note, having derived it unaided three times over (`engine`, `skin`, `protos`). Three derivations of one pattern is the report; the gap was that FkLua never wrote it down.

**Q5-b, a config the data stage COMPUTES, is closed by the engine.** `ModData` — prototype type `mod-data`, `data` a `dictionary[string -> AnyBasic]` plus an optional `data_type` — is read at runtime through `LuaPrototypes::mod_data`, and both halves bind at every committed pin.

**PROBED 2026-08-30 ON 2.0.77, AND IT ANSWERS MORE THAN THE DRAFT ASKED.** The draft's recommendation was not to publish the `mod-data` half until somebody had run `--dump-data` over a guest emitting one. That ran, and the read side ran in the same session:

```
mod-data present in data.raw: True
entries: ['r3probe-config']
data_type: config
data: {"enabled": true, "label": "mining-speed", "nested": {"inner": "yes"}, "rungs": 8, "scale": 0.05}
```

and then, from the CONTROL guest's `fk_on_init` in a `--create` of the same mod, through `ModDataRaw()` + `Get()` + `LuaModData.Data()`:

```
R3PROBE data_type is config
R3PROBE blob has 5 keys
R3PROBE   enabled = bool true
R3PROBE   label = str mining-speed
R3PROBE   nested = tag 6
R3PROBE   rungs = num 8000/1000
R3PROBE   scale = num 50/1000
```

Five keys out, five keys back, the nested table arriving as a map and both numbers exact. **So the channel is proven end to end rather than inferred from the bindings**, which is a stronger position than the draft's recommendation asked for.

**Q5-c, a config selecting COMPILED CODE, is refused and the queue amendment that asked for it is withdrawn.** The ports campaign contains no mention of build tags at all, and the refusal stands on its own terms: a build tag is fixed when the author compiles and a startup setting is chosen by the player, so the two can only ever agree about the DEFAULT.

**It is deliberately NOT an `fklua.toml` key.** A config in the manifest that both guests then have to agree with is Q5's own defect with the second copy moved into a TOML file — and `agents/abi.md` already refused the manifest for the callback seam on that ground, citing Q5 by name. The Go package IS the single source.

**Two residuals, stated.** The Rust shared-crate half is the same shape and is unbuilt here: a crate declaring no features is outside the v2-resolver feature-unification hazard that makes the collector a command-line flag, but "therefore" is not a measurement. And `AnyBasic` means a `mod-data` blob is data rather than a value, so the guest still writes a decoder — much smaller than a base-N string codec, and it is the residual.

The user-facing page is `docs/data-stage.md`, "Sharing one config between the two stages".

## Open items

- **The golden has TWO lines per engine now, and 2.0.77, 2.1.20, 2.1.24 and 2.1.28 have them.** The 2026-08-30 settings->data round-trip change invalidated every earlier line (2.0.77, 2.1.16, 2.1.17) at once and the file was re-taken from scratch; the 2026-09-07 row tag then re-took 2.0.77 again as a `default` and a `flipped` pair. base's own prototypes move between series, so a hash taken on one engine says nothing about another, and an engine with NO line reads as "record it" rather than as a failure. The 2.1.20 pair was taken on 2026-09-23, the 2.1.24 pair on 2026-11-05 and the 2.1.28 pair on 2026-12-24; take a pair whenever a new engine is installed, and the script prints both lines to append. The mod-set column is what makes a series difference legible, since 2.1 bundles `recycler` and 2.0.77 does not.
- **The tier-2 per-leaf cost is derived, not measured.** D-clone's 150-vs-2500 leaf comparison is arithmetic over measured leaf counts; the microseconds are not. If a future round wants a number, measure `read_dyn`/`write_dyn` over a real prototype under `lua52f` before committing to any optimisation.
- **`settings-updates` and `settings-final-fixes` are deliberately unwired.** Factorio's settings family is three rounds and `StageHooks` carries only the first: nothing has needed to patch another mod's SETTING the way `data-updates` patches another mod's prototypes, and wiring one is a one-row `StageHooks` addition plus a stage id the day something does. Written down 2026-08-30 so the omission is a decision rather than a gap nobody noticed; note the stage ids are the ABI, so a new round APPENDS an id rather than renumbering.
- **The mod-settings.dat layout is measured on 2.0.77 and assumed unchanged on 2.1.** It was probed downstream against 2.0.77's own file in both directions, and `internal/modsettings` refuses rather than guesses on anything outside it: an unknown node type, a length that runs off the end, and bytes left over after the root all name their offset. Nothing has probed a 2.1 file. The check is one command on a machine with that branch installed (`fklua modsettings read` on the install's own file), and the committed engine file would gain a 2.1 sibling.
- **Only the flipped row's BOOL is exercised in game here.** The example guests declare one setting, so the gate's flipped row carries one bool. The other three node types (double, signed 64-bit, string) are covered host side and by the downstream library whose in-game row carries all four; the JSON shape is byte-for-byte interchangeable between the two (measured 2026-09-07: `fklua modsettings write` over FkRecipes' own `testdata/ingame/flipped.json` reproduces its committed 609-byte golden exactly, `cmp` exit 0). A second setting in the examples would close it here, at the cost of re-taking both golden rows.
- **What `run-dataprobe.sh` cannot settle, because `--dump-data` stops before a game exists.** `research-unit-empty` measures that a unit with no packs LOADS; whether such a research ever completes for a player is a runtime question and the probe has no runtime. The same wall stands in front of everything about how a localised string RENDERS: the parameter and nesting limits are measured exactly, and whether a composed multi-line description is readable in the settings-screen tooltip, whether `\n` becomes a line break there, whether that screen's text field has a length limit of its own and whether rich text renders as an icon inside it are all client questions. A client session is what settles them; nothing headless can, and a probe case that claimed to would be measuring the loader and reporting on the GUI.
- **`helpers` is userdata at both stages** and was not enumerated. If a future data-stage need wants `helpers.*`, probe it before designing around it.
- **`load()` and `string.dump` are present at the data stage.** Nothing here uses them and nothing should; a future "just `load()` the chunk" shortcut would bypass the factory shape the whole thing rests on.
- **A guest that hooks several stages pays a fresh instantiation per stage.** That is the design (nothing carries across a stage boundary anyway) and it is also an unmeasured cost: the parse is what the table above bounds, and `_initialize` per stage is not separately measured.
