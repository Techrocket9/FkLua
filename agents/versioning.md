# API versioning

`fklua api pull | list | diff`, and how a Factorio upgrade is meant to go. **Read before touching `internal/factorio/apidiff.go` or the `api` command.**

**Status: M9 is complete.** `api pull/list/diff/check`, `docs`, `fklua.toml`/ `.lock` and the weekly regeneration bot are all built, and both gates are met.

---

## Why this is a feature and not a chore

Factorio ships breaking API changes on its own cadence, and `latest` is routinely ahead of a typical install — 2.1.12 against a 2.0.77 install while this was written. "Will my mod survive the upgrade" is a real question with a mechanical answer, and answering it without building anything is the point.

Two version axes, and only one of them moves:

- **`api_version`** — the JSON schema. **6**, and stable across every version seen. One generator serves N data sets because of this, which is why a change to it is the single most dangerous thing the diff can report.
- **`application_version`** — the game. This is what actually changes.

**And there is a THIRD axis this file used to leave implicit, which is the one that gets confused: the PIN is not the ENGINE.** The pin — `DefaultAPIVersion`, `fklua.toml`'s `api`, `--api=` — is a BUILD-TIME choice of which `runtime-api.json` the bindings and the packaged member table come from. The engine is whichever Factorio a player launches, and nothing in the repo knows it; a guest that needs to know asks `helpers.game_version` at RUN TIME. They touch in exactly one place, `info.json`'s `factorio_version`, which is a claim about the ENGINE and merely DEFAULTS to the pin's major.minor.

Two consequences, and both have already cost something:

- **The default pin is the general-availability release** (2.1.28 since 2026-12-24; 2.1.24 from 2026-11-05, when stable moved to the 2.1 series; 2.0.77 before that), not the newest description committed. A default is what an author who pinned nothing ships to players. This machine's in-game gates package with the INSTALLED engine's series whatever the pin is — see `scripts/lib-engine.sh`, which is the one place that derivation lives — and they ran on the matching install both days the pin moved within 2.1.
- **A run-time floor is not a pin floor.** fkipc requires an engine of 2.1.14 or newer and gates on `helpers.game_version`, so a GA-pinned mod gets the whole library on a newer engine with no rebuild and no repin. Every member it calls is in the 2.0.77 description.

**And moving the pin is a BUILD-IDENTITY change, not only a bindings change.** `fklua mod` folds the resolved `--api` version into the build stamp a save records (`cmd/fklua`'s `buildID`; the construction is in [`agents/guests.md`](agents/guests.md), "Recompiling, and `fk_migrate`"), so repackaging the same wasm against a new pin fails `same_build()` and the load takes the rebuilt-guest path. That is the point rather than a cost: member, event and define ids are dense sorted indices over one version's set, so a pin bump shifts them wholesale, and the packaged tables reach into the guest heap — a cached buffer's size comes out of the packaged event table, a cached define id is a per-build number. Before 2026-08-07 the stamp hashed the wasm alone and those two packages shared one identity. **So a pin bump costs a guest its heap, exactly as a recompile does** — which is what `api diff`'s classification is for, and one more reason to bump deliberately rather than incidentally.

**And a pin bump does NOT move the mod's version, which is what made this the worst case of a defect fixed on 2026-08-07.** The rebuilt-guest path was reached from `on_configuration_changed` alone, and Factorio raises that for a mod-set change; a repackage against a new pin leaves `info.json` untouched. So "takes the rebuilt-guest path" above was, for two milestones, only half true: `state_load` declined the heap and nothing finished the job — no migrate dispatch, no warning, and no republished stamp, which left the save self-inconsistent and every later load declining again. The decline is now acted on at the first replicated dispatch as well; see CLAUDE.md, "a declined heap".

## `api pull` — **built**

```sh
fklua api pull 2.1.12          # from lua-api.factorio.com
fklua api pull --from-install  # from the local game's doc-html
```

Writes `api/<version>/runtime-api.json`, which is **committed**. A build must never reach the network and CI must never depend on lua-api.factorio.com being up, so pulling is a deliberate, separate act.

**The version comes from the file, not from the argument.** `latest` is a real endpoint that resolves to whatever shipped most recently; trusting the argument would file it under a directory named `latest` that silently means something else next month. The command says so when they differ.

## `api diff` — **built, and this is M9's gate**

```sh
fklua api diff 2.0.77 2.1.12              # markdown, breaking first
fklua api diff 2.0.77 2.1.12 --breaking   # just the breaking list; exits 1 if any
fklua api diff 2.0.77 2.1.12 --json d.json
```

`census.json` answers *how much* moved; this answers *what* moved and whether it breaks you. Neither substitutes for the other — a release that removes one member and adds one leaves every census count identical.

### The classification, drawn from the guest's side

| | |
|---|---|
| **BREAKING** | a guest that compiled before may now fail or behave differently |
| **additive** | new surface; nothing that existed changed |
| **cosmetic** | descriptions and examples; regenerating differs, behaviour does not |

Two calls that are not obvious, and both follow from FkLua's wire format rather than from Lua's semantics:

- **Adding a parameter is BREAKING**, though Lua would not care. Arguments are laid out positionally in a fixed block, so a new one moves every offset after it and a guest built against the old layout writes into the wrong slots. The same applies to a new field in a table concept or an event.
- **A union gaining an alternative is additive**, losing one is breaking. Tier 2 carries a union dynamically, so a reader tolerates a new arm; a writer of a removed arm does not.
- **A VARIANT-GROUP FLIP IS BREAKING IN BOTH DIRECTIONS**, and it is the third call that follows from the wire rather than from Lua. Both generators branch on a method's (or a table concept's) variant-group count being zero: with none the shared parameters lay out as a tier-1 struct or as positional arguments, with any the whole argument table crosses as ONE tier-2 value. So a member that gains its FIRST group or loses its LAST changes the shape of every call to it, and a binding compiled before the flip writes a block where the host now decodes a tier-2 value. Gaining one is additive in Factorio's terms and is not additive here, which is `takes_table`'s own reasoning one field over.

  **The diff never read them until 2026-08-30, and the blind spot was real rather than theoretical.** `LuaSimulation::get_widget_position` is `(data, data2, type)` with no variant groups at 2.1.14 and `(type)` with **sixteen** at 2.1.16: the old walk reported two parameters removed, which is breaking and is the wrong cause, and had the shared parameters happened not to move it would have reported nothing at all. For a table CONCEPT it reported nothing either way, because the signature comparison short-circuits on two identical field lists and a signature does not carry variant groups. The queue amendment that asked for this said zero instances existed in any shipped pair; that pair is the counter-example and it is pinned by name rather than asserted away.

  **What is reported is the FLIP and not the groups' contents.** Past the flip a group's parameters are keys inside a tier-2 value the guest writes by name: nothing about the wire depends on them, the engine validates them, and reporting them costs about twenty findings per committed pair against a list whose whole value is that a human reads it.

An attribute's readability and writability **are** the presence of `read_type` and `write_type`, so one comparison covers both the access and the shape.

### Field-level, because the list is meant to be read

A table concept's whole signature is unreadable at API scale — a `BlueprintControlBehavior` renders as ~900 characters of which four matter. So two tables diff **field by field**, and two unions by alternative:

```
BREAKING  AccumulatorBlueprintControlBehavior — field "output_networks" added, which moves the fields after it
BREAKING  LuaAssemblingMachineControlBehavior::include_fuel — attribute removed
BREAKING  FluidBoxFilter — concept removed
```

The whole-signature form survives as the fallback for shapes that are not comparable field-wise: "it changed, and here is both" still beats silence.

### 2.0.77 → 2.1.12, measured

**220 breaking, 644 additive, 52 cosmetic.** The breaking set is mostly one shape — 2.1 added circuit-network selection to nearly every blueprint control behaviour, and each new field moves the offsets after it.

`TestAPIDiffClassifiesAgainstAHandCheckedExpectation` is the gate. It names specific changes verified against the raw JSON rather than asserting a total: a test pinning "220 breaking" would pass whatever the classifier did, as long as it kept doing it. It also asserts that additive **outnumbers** breaking, which a classifier that called everything breaking would fail while passing everything else.

Two properties worth their own tests: a version against itself produces the **empty** diff, and a schema bump is always reported.

#### `defines` is diffed at BOTH levels, and the value level is the one a guest stands on

`diffDefines` compared **top-level group names only**, so `defines.inventory` disappearing was reported and `defines.inventory.furnace_result` disappearing while the group survived was not. **Twenty of the 220 breaking changes above are exactly that shape**, and every one of them was invisible — to `api diff`, and therefore to `api check`, which reads the diff.

The distinction is not cosmetic: **a `fk.define` id is a dense index over the flattened VALUE paths** (`definePaths`, `internal/factorio/gen.go`), so a value is what a guest bakes an id for and a group is not. `defines.events` is excluded from the walk on both sides because `GenerateDefines` excludes it — the events table resolves its own numbers, and offering a guest both spellings of `on_tick` would be a trap.

Both levels are reported. A removed group produces its group finding **and** a finding per value it took with it, which is not noise: the group line is what a human reads and the value lines are what `api check` cross-references a surface against. The group findings are exactly what they were, so nothing that already read them moves.

**One walk, called twice.** `definePaths` is the function `GenerateDefines` assigns ids over *and* the one `diffDefines` compares — the AD5 rule, and here it has teeth in both directions: a copy that drifted by one rule (the events skip, say) would either report a define as removed that no guest could ever have read, or say nothing about one that every guest reading it lost.

`TestDiffNoticesADefineValueRemovedFromASurvivingGroup` drives both arms of the walk (a value directly under a group, and one under a subkey), the additive direction, and the removed-group case where the two levels must BOTH fire; its anti-vacuity clause requires the group to be reported as surviving, so it cannot pass on a diff that only sees groups. `TestTheCommittedDescriptionsDisagreeAboutDefineValues` derives the twenty real ones from the two descriptions rather than naming any, and checks the reverse direction reports them as additive.

## `api check` — **built, and this is M9's other gate**

```sh
fklua api check my-mod.wasm --to 2.1.12
```

The plan calls this the feature that matters most to a mod author, and the reason is arithmetic: 2.0.77 → 2.1.12 has **220** breaking changes and a typical mod touches a few dozen members, so the honest answer for most mods is "none of them are yours" — but only a cross-reference can say that, and without one an author reads 220 lines hunting for the four that matter.

```
# api check: 2.0.77 -> 2.1.12 (from: fklua's default pin)

This guest touches 1 member(s), 0 event(s), 0 define(s) and 0 named type(s).

**1 breaking change(s) affect this guest**, out of 220 in the release.

- `LuaAssemblingMachineControlBehavior::include_fuel` — attribute removed
```

The manifest is not new work. `UsedMembers` already recovers exactly which members a compiled guest references, because the table pruner needs the same answer to ship 1 KB instead of 1,032 KB.

**The surface is members, events, DEFINES and named types.** Four scans, and the check consumes all four:

- **Members and events** are what the guest calls and subscribes to, by the constant ids the pruner already recovers.
- **Defines** are the `defines.*` VALUES it reads, as dotted paths carrying the `defines.` prefix so they are the same strings the diff reports. `UsedDefines` has existed since the pruner needed it and **this file did not consume it**, so a guest holding an id for a value a release removed was told `clean`, exit 0. That is the quiet direction as well as the wrong one: `fk_mod.lua`'s resolver returns **0** for a path this Factorio does not have, so the guest reads a wrong constant rather than failing. `SurfaceOf` folds `definesComplete` into `Complete` for the same reason it folds the other two.
- **Named types, from member signatures AND from event payloads.** A guest calling a member whose argument is a `MapGenSettings` breaks when `MapGenSettings` gains a field, even though the member itself did not change — so the check collects every named type reachable from the signatures it uses, recursively through structs, arrays and dictionaries. Without that it would miss the *dominant* shape of the 2.0.77 → 2.1.12 breakage, which is table concepts gaining fields. The **payload** half is the same argument one door along, and the event loop did not make it: an event's scratch block is laid out from its fields, so a concept one of them names gaining a field moves every offset after it in a reader the guest was compiled against, while the diff says nothing at all against the event's own name.

  **The payload half is not redundant with the signature half**, and that is measured rather than argued: at the 2.0.77 pin 40 of 219 events name a concept, and **five of those concepts are reachable ONLY through an event payload** — `OldTileAndPosition` across the six tile events, plus `PathfinderWaypoint`, `PostSegmentDiedData`, `SelectedPrototypeData` and `LuaLazyLoadedValue`. No member a guest could call ever puts one of them on a surface, at any pin, so the member loop cannot cover for this one.

  **No committed pair can produce the finding**, which is why it is fixtured rather than driven from real data: **zero** concepts named by any event payload moved between 2.0.77 and any 2.1.x description committed here. So the impacted case is a synthetic `Report`/`EventReport` in `internal/factorio/apicheck_test.go` — a subscribed event whose payload names a concept the diff calls broken, asserted to arrive as `match: "concept"` and *not* `event`, since the event did not move, with a second unsubscribed event's concept required to stay OUT of the surface, which is the control an implementation collecting every payload would fail. The half that does run on real data is `TestSomeConceptsAreReachableOnlyThroughAnEventPayload`, which derives an event-only concept from the committed description and requires a one-event surface to carry it: that is what anchors the fixture to something that exists. **Confirmed red** by deleting the payload loop — four assertions, the real-data one among them (`a guest subscribing to CustomInputEvent depends on "SelectedPrototypeData" and the surface does not carry it: []`).

**Every table `SurfaceOf` resolves ids against must come from the `from` description.** Member, event and define ids are all dense per-version indices, so resolving them against anything else names different things — silently, since every id still resolves to something. It is the same requirement `TestAPICheckCatchesABrokenGuest` records for members, one axis wider.

### The exit code is a contract, and `--json` is the interface

Exits non-zero when something breaks, so CI can gate without parsing. **It also exits non-zero when the scan was incomplete** — if a member, event or define id was not a compile-time constant the check cannot see everything, and unproven is not a pass.

**Since 2026-08-25 there are THREE codes, because "your guest is fine" and "you misspelled the version" were both 1** and nothing but a human reading stderr could tell them apart. `api check` is the one command here that answers a *question* rather than performing a task, so two of its three outcomes are successful runs:

| exit | meaning | `verdict` |
|---:|---|---|
| **0** | nothing this guest uses breaks between the two versions | `clean` |
| **1** | something does | `impacted` |
| **1** | the scan could not see everything the guest reaches | `unproven` |
| **2** | the check could not be RUN: a bad flag, an unreadable module, a version this installation does not have | — none; nothing is printed to stdout |

0 and 1 keep exactly the meanings they had, so a job gating on non-zero is unaffected; 2 is carved out of what used to be 1 and reaches only paths that checked nothing. The plumbing is `exitError` in `cmd/fklua/main.go` — a status a subcommand chose deliberately, printed and unwrapped by `reportExit`. It is scoped to `api check`: `api pull|list|diff` still exit 1 on an error, and `api diff --breaking`'s own `os.Exit(1)` is untouched.

**`--json` writes one verdict object to stdout and the human table is not printed at all in that mode.** The split is the recorded lesson from `api list`: *a human-facing table is not a data interface however much it looks like one*, and the weekly bot that read this repo's own legend line as a version is what that cost. The table stays free to grow a sentence; the document does not.

```json
{
  "from": "2.0.77",
  "to": "2.1.16",
  "from_source": "stamp",
  "guest": "dist/observer.wasm",
  "verdict": "impacted",
  "complete": true,
  "exit_code": 1,
  "surface": { "members": 12, "events": 3, "defines": 4, "concepts": 8 },
  "breaking_total": 241,
  "ignored": 240,
  "findings": [
    {
      "what": "LuaAssemblingMachineControlBehavior::include_fuel",
      "kind": "breaking",
      "match": "member",
      "detail": "attribute removed"
    }
  ]
}
```

Four properties are the contract rather than the rendering, and each has a test that fails when it moves:

- **`from` and `to` are the RESOLVED versions, always**, taken from the descriptions' own `application_version`, and **`from_source` says WHICH OF FOUR RULES chose `from`** — `flag`, `stamp`, `manifest` or `default`, a closed set in `internal/factorio/apicheck.go` beside `Match`'s. The four routinely resolve to the same string, so the version alone cannot say which question was asked, and the default has moved under this repo twice. **`VerdictDoc` REFUSES a `FromSource` outside that set, the empty string included**, rather than defaulting one: the command line always resolves a rule, but a `CheckResult` assembled in Go by a library caller does not, and `"from_source": ""` is a document that broke its own contract while looking exactly like one that kept it. Defaulting would be worse — it would NAME a rule that did not fire. The report's header carries the same fact in words, through `FromSourcePhrase`, whose default branch says a value is *unrecognised* rather than handing back the raw token (`(from: env)` reads like a phrase somebody wrote). See "Which description the ids are decoded against" below.
- **Field names are lowercase_snake and the key SET is pinned**, top level, `surface` and a finding alike. A typed unmarshal is silent about a renamed field, which is exactly the drift a consumer meets in production, so the test reads the keys as raw JSON and requires the set exactly — adding a field is an edit to that list.
- **`findings` is `[]` and never `null`.** `encoding/json` reads both as an empty slice, so this is a property of the BYTES and is asserted on them.
- **`match` says why a finding reaches this guest** — `member`, `event`, `define`, `concept`, `class` or `schema`. It is the question a reader has after "what moved": a `MapPosition` gaining a field is a type the guest never named, and it is here because a member it calls takes one. The values are a closed set in `internal/factorio/apicheck.go` and nowhere else.

`ExitCode()` is **derived from** `Verdict()` rather than decided beside it, because two functions answering one question is how a table and the code behind it come apart — which is this file's own most-repeated shape.

**`api check --json` is a BOOLEAN where `api diff --json` takes a PATH**, and that is a deliberate divergence rather than an oversight: this one's whole job is to be captured by the shell that ran it, and making a caller name a temp file to read one verdict is a worse interface bought with symmetry. It is the **E1 shape** (one flag spelled two ways across two commands) and E1's own conclusion is that the split is a trap only when getting it wrong is quiet — so `api check` refuses a **second positional argument** now, naming the difference, where it used to silently overwrite the guest path with it. `--json out.json` is the thing somebody types out of habit, and it is an error with an explanation rather than a check of a file that is not a module.

### Which description the ids are decoded against

**`--from` names the description the guest's ids are INDICES INTO, and until 2026-09-01 it defaulted to `DefaultAPIVersion` — a fact about the fklua BINARY and about nothing else.** Filed by WormholeBelts as its FKLUA-GAPS item 9, reproduced here with a `.wat` guest exporting `fk_api_pin_2_1_17` and calling member id 4500: `fklua api check g.wat --to 2.1.17` reported `from` 2.0.77, **`surface.members` 0, verdict clean, exit 0** — a guest that calls a member told it touches nothing — while `--from 2.1.17` reports the one member. The other direction is as quiet and worse: the same module read from 2.0.77 invents a removal of `LuaEntity::mining_progress`, a member that guest has never called, and exits 1. Nothing warned, because every id still resolves to *something*.

**Four rules, most-knowing first**, in `checkFrom` (`cmd/fklua/api.go`):

| rule | `from_source` | what it is |
|---|---|---|
| an explicit `--from` | `flag` | what the caller asked for |
| **the guest's pin stamp** | `stamp` | **the FACT.** `fk_api_pin_<version>` exists precisely to name the description a binding set's ids were assigned over, which is this question verbatim — and it was sitting in the module unread |
| `[fklua] api` in an `fklua.toml` in the working directory | `manifest` | the project's stated INTENT, for a guest carrying no stamp. Read through `loadProject`, the same reader `fklua mod` uses |
| `DefaultAPIVersion` | `default` | the last resort, **unchanged**, which is the whole of the compatibility: an unstamped guest with no manifest resolves to exactly the version it always did |

**Four refusals, all exit 2** — the check could not be RUN, nothing on stdout — because each leaves no description the ids could honestly be decoded against, and answering anyway is the defect above rather than a rounding error. Three are about the module and the fourth is about the rule that would have answered instead:

- an explicit `--from` that **contradicts a single stamp**, in `checkAPIPin`'s two-sided shape (what asked for X, what the module says, why dense ids make the other reading a fiction, and the two ways out: drop `--from`, or pass the stamp's version). Compared as **mangled export names** (`PinExport(flag) == stamp`) rather than by recovering the stamp's version, so it holds for a description this checkout does not carry as well as for one it does;
- **two stamps**, whatever they name and whatever `--from` says: the two sets disagree about every id past their first difference, so at most one half is being read correctly under any description. `fklua mod` refuses the same arrangement;
- a stamp naming a version **this checkout has no committed description for**, which names `fklua api pull <version>`. **Every refusal that prints a version it had to READ BACK out of an export name says so**, in one shared NAMING half (`guessCaveat`), because `PinExport` writes every character outside `[0-9A-Za-z]` as `_` and has no inverse: `_` stands for whatever separator the real version uses. That is exact for a version spelled in digits and dots, which every Factorio release has been, but it is a reading rather than a lookup, and the contradiction refusal in particular tells the reader to TYPE it (`PASS THE STAMP'S VERSION`). **The ACTIONABLE TAIL — pass the real spelling as `--from` — is a second half, and it goes only to the two refusals `--from` can change.** The two-stamp one returns before the flag is read, so instructing its reader to type a spelling buys them a second run printing the same words, two lines under a body saying a guest may link exactly ONE and there is no description this check could decode it against. The naming half still belongs there: it is what stops a reader grepping for a directory spelled `9.9.9`. A refusal naming a version this checkout does carry a description for gets neither half, since "this might not be how it is spelled" about a directory name read off disk is noise;
- an **unstamped** guest checked beside an `fklua.toml` that is **there and unreadable**. `loadProject` hard-errors on any key it does not know, which is what an older fklua makes of a manifest a newer one wrote, so this is ordinary rather than exotic — and the raw error (`fklua.toml: line 7: unknown key "some_future_key" in [fklua]`) is a sentence about a file the caller never mentioned. It is **wrapped in the same two-sided shape**: the module carries no stamp, so the working directory's manifest was consulted for `[fklua] api`; here is what it said; pass `--from` to answer without it, or run from a directory that has none. Falling through to the default instead is the defect this resolver exists to close.

**A stamp that DISAGREES with the manifest is a NOTICE on stderr, not a fifth refusal**, and the distinction is the whole point: `api check` answers a question about a GUEST — which description are this module's ids indices into — and the stamp is the fact that answers it, so proceeding from the stamp is right even when the project pinned something else. Answering *silently* is not, because `fklua mod` **refuses that exact pairing** rather than choosing (`checkAPIPin`: a packaged table whose ids were assigned over another description answers the guest's calls with different members, silently wherever the kinds line up, in a lockstep game). So a caller reading a clean verdict and then packaging is walking into a refusal, and one reading it as covering the build the PROJECT would make has read it wrong. The notice names both sides and both ways to reconcile them; the exit code, the verdict and stdout are untouched, since `--json`'s contract is that nothing else lands there. **It is a function of (stamp, manifest) and fires whether or not `--from` was typed**, which is not a detail: `checkAPIPin`'s refusal reads the stamp and the packaging pin and has never heard of the flag, so the arrangement is exactly as present when the caller typed `--from` naming the stamp's own version, and `--from PIN --to PIN` is the shape a downstream harness types as a same-pin gate. Hanging the notice off the untyped rule instead left the one arm a real harness reaches silent, which is what the re-review found. Only one of `checkFrom`'s own refusals pre-empts it, since those resolve no version at all. **It names the rule that ACTUALLY answered**, through `FromSourcePhrase` rather than a phrase spelled a third time beside the report's header and the document's `from_source`: both arms reach the notice and they resolve through different rules, so a sentence hard-coding the stamp is wrong on the `--from` arm — two lines above a header, and one JSON field away, that say otherwise. **And it promises no verdict**, because it prints before either description is loaded: a `--to` this checkout has no description for produces the notice and then a refusal, with nothing on stdout and no report at all.

**`--from` is refused when it is typed EMPTY** — `--from ""`, which is `--from "$PIN"` with `PIN` unset — with the words `--from` with no value at all gets. It is a refusal rather than a fifth arrangement because the resolver has three rules behind the flag: reading "was a flag typed" off an empty string collides with a value a caller can pass, so an empty `--from` would resolve from the stamp or the manifest and report that in `from_source` to a caller that believes it named a version. `checkGuestFromArgs` carries a `fromTyped` bool beside the value and `checkFrom` takes the bool.

**`--from` equal to `--to` stays legal** — a downstream harness uses it as a same-pin gate — and on a stamped guest it has to be the stamp's own version, which is the same rule as any other explicit `--from`.

*Enforced in `cmd/fklua/apicheck_test.go`: `TestAPICheckResolvesFromTheGuestsOwnPinStamp` (the reproduction as an assertion — the member id is DERIVED to be past every id the default description assigns, so the old resolution reports an EMPTY surface for a guest that calls one), `TestAPICheckRefusesAFromThatContradictsTheStamp`, `TestAPICheckAcceptsAFromThatMatchesTheStamp` (its control: a resolver refusing every `--from` on a stamped guest would pass the refusal test and break the gate the flag exists for), `TestAPICheckRefusesAGuestLinkingTwoBindingSets`, `TestAPICheckRefusesAStampItHasNoDescriptionFor`, `TestAnUnstampedGuestWithNoManifestResolvesToTheDefault` (the compatibility half), `TestAnUnstampedGuestResolvesFromTheManifest`, and `TestEveryFromSourceIsReachableAndDistinct`, which drives all four end to end and fails if two of them collapse — the failure every single-rule test above stays green through. Confirmed red by restoring the old resolution: six of the eight fail, the stamp one on `surface.members` 0 against 1 with the id it called named in the message. The document's field set is a ninth, red-proven by dropping the `json` tag.*

*Nine more cover the three review rounds' findings, each red-proven against the defect it names: `TestAPICheckRefusesAnEmptyFrom` (both arms, since the sentinel would have been read as silence at the stamp AND at the manifest; red on `fromTyped = fromFlag != ""` restored), `TestAPICheckRefusesAnUnreadableManifest` (two arms: a key this fklua is older than, and no `[fklua] api` at all, which is what makes the dropped `proj.API != ""` guard's absence load-bearing; red on the bare `return err`), `TestAStampThatDisagreesWithTheManifestIsNoticed` (the notice on stderr, exit 0 and the verdict untouched, over BOTH arms: no `--from`, and a `--from` naming the stamp's own version, which is the shape a harness types; red on dropping the call, and red on the typed arm alone when the call is hung off the stamp rule the way round one shipped it), `TestTheReportHeaderNamesWhereFromCameFrom` (the header phrase, which nothing else in the file reads; red on collapsing `Report()` to the old heading), `TestTheAPIUsageNamesEverySubcommandItDispatches` in `cmd/fklua/api_test.go` (both the no-subcommand usage line and the unknown-subcommand line must name every case `runAPI` dispatches, and the list is PARSED out of that switch rather than spelled a fourth time; red on either line losing `check`), and in `internal/factorio/apicheck_test.go` `TestEveryFromSourceHasAReportPhrase` (the closed set pinned as four literals, each with a distinct phrase that is not its own token; red on `return src`), `TestAVerdictDocumentRefusesAnUnresolvedFromSource` (red on removing the guard, which then emits `"from_source": ""`) `TestAReportWithNoResolutionRuleSaysSoInItsHeader` (the other half of that closed set: `Report()` prints `FromSourcePhrase`'s loud phrase for a source outside the set rather than the heading this command had before the field existed, which would read as an older fklua's output; red on restoring the `if r.FromSource != ""` branch), and `TestTheDivergenceNoticePromisesNoVerdictItMayNotProduce` (the notice fires before either description loads, so a `--to` with no committed description is the arrangement where nothing follows it; the exit 2 and the empty stdout are asserted FIRST, since the property is vacuous against a run that produced a verdict after all, and the notice's own presence is the second tooth; red on the sentence pointing at anything below itself). **The guess caveat is arms on three existing tests rather than a tenth**: the contradiction and two-stamp refusals each grew a committed arm and an uncommitted one, the uncommitted-stamp refusal asserts it unconditionally since that branch is a reading by construction, and the two-stamp refusal grew a `--from`-typed arm plus a tooth requiring the ACTIONABLE TAIL absent — derived as the difference between the caveat's two forms rather than spelled a second time, so a `guessCaveat` whose halves collapsed back into one string fails there rather than passing. Red on `guessCaveat` emptied (all three, the committed arms included, because every message contains the empty string, which is what makes those arms the anti-vacuity tooth), red per site on one call passing `true`, and red on the two-stamp call site passing the tail.*

### The gate is a deliberately broken fixture, plus a control

A check that reports "clean" for every guest passes trivially and is worth nothing — and that is the live failure mode, because most guests really are unaffected by most releases, so a broken implementation looks identical to a working one on real input.

`TestAPICheckCatchesABrokenGuest` builds a guest that calls an attribute removed in 2.1.12 and asserts it is reported: **1 hit**, everything else ignored. The control is `examples/api`, which must come back clean — without it, a check that reported every breaking change would pass the first half. That control is now a stronger one than it was: `examples/api` reads `defines.direction.east` and `defines.inventory.chest`, so it exercises the define arm as well, and both survive 2.1.12.

**The define arm has its own three, in `cmd/fklua/apicheck_test.go`, and they are a separate gate because a guest can reach a define without calling one member.** `definingGuest` is a `.wat` whose only import is `fk.define`, so its member and event surfaces are empty and any finding it produces has to be the define's: `TestAPICheckNamesADefineTheUpgradeRemoved` reads a value 2.1.12 removes and must come out `impacted` with `match: "define"`, `TestAPICheckIsCleanForAGuestReadingASurvivingDefine` reads one both versions have and must come out `clean`, and `TestAPICheckWillNotCallAGuestWithAComputedDefineIDClean` puts the id in a parameter and must come out `unproven` — which is the arm that fails if `definesComplete` is ever dropped out of the AND. Both paths are DERIVED from the two descriptions, and the impacted one additionally requires the value's GROUP to survive, so the finding cannot have come from the group-level walk. **Confirmed red** by leaving the used-define set out of the surface, which is exactly what shipped: the same guest reads `"verdict": "clean"`, `"exit_code": 0`, `"surface": {"defines": 0}` against 220 breaking changes, all ignored.

**The status and the document are gated separately, in `cmd/fklua/apicheck_test.go`, and without a toolchain.** Both members are DERIVED from the two committed descriptions at test time — the impacted one is a member whose own identity is in the breaking list, the clean one is the first member whose identity, class and every named type in its signature all survive — and the guest is `stampedGuest`'s hand-written `.wat` calling one member by a constant id. An id baked into a test file is one that quietly stops discriminating the next time either description is regenerated. Anti-vacuity is explicit on both sides: the clean case fails if the diff has no breaking change in it at all, and the impacted case fails if `ignored` is 0, which is what a check that reports everything looks like. Confirmed red four ways — the verdict inverted, exit 2 collapsed back into 1 (all six operational cases fire), `findings` emitted as `null`, and one field renamed to lowerCamel.

## `fklua init` and `fklua lock` — **built**

`fklua.toml` is what an author writes; `fklua.lock` is what the toolchain derives. The split earns its keep for a specific reason here: the bindings a project builds against are **generated**, so "which API did this come from" is not answerable from the source tree unless something records it.

```toml
[mod]
name = "my-mod"
version = "0.1.0"
factorio_version = "2.0"

[fklua]
api = "2.0.77"
lang = ["go", "rust"]
```

`fklua lock --check` distinguishes three failures, because each means something different and each has a different fix:

| | |
|---|---|
| the pin moved | `fklua.lock` pins 2.0.77 but `fklua.toml` says 2.1.12 — run `fklua lock` |
| the description moved | the `runtime-api.json` for a **pinned** version changed underneath the lock, which should be impossible; something edited `api/<v>/` |
| the bindings moved | generated code was edited by hand, or `gen-bindings` was not re-run |

The tree hash covers **paths as well as contents**, over a sorted list. A hash that depended on readdir order would differ between machines and the lock would be worthless; one that ignored paths would not notice a generated file being renamed.

**The TOML reader is hand-rolled**, and rejects an unknown key rather than ignoring it. `go.mod` requires exactly `watgo` and a config file with six keys does not justify breaking that — but the strictness is the load-bearing part: `apy = "2.0.77"` silently doing nothing would leave the project unpinned while `--check` compared against the default, and nothing would ever say so.

## The pin stamp, and repinning a vendored checkout — **built**

Everything above is about *which* pin a project chooses. This is about what happens when a single build ends up with **two**, which it can do without anybody choosing anything.

### The arrangement, which is structural rather than a mistake

`fklua mod` packages the member, event and define tables at the project's pin. The guest's ids come from generated bindings. Those are produced by two different commands at two different times, and **each succeeds on its own** — so until 2026-08-08 nothing checked the pair, and a mismatch had no symptom except the guest calling different members.

The way a consumer reaches it without doing anything unusual:

| set | generated from | who imports it |
|---|---|---|
| the project's own `guest/go/fkapi` | its `fklua.toml` pin | its own guest code |
| the **vendored FkLua checkout's** `guest/go/fkapi` | whatever upstream committed — `DefaultAPIVersion` | **`fkipc`**, and every other library package living in that guest module |

`fkipc` is hand-written and lives *inside* `guest/go` (and `guest/rust`), so it imports **that module's** `fkapi` — not the consumer's. A consumer that vendors a checkout and pins anything other than the default therefore links bindings at the default and packages a table at its own pin, by construction.

**Measured downstream at pin 2.1.14 against committed bindings at 2.0.77:** `fkipc` subscribed to event **207** believing it was `on_udp_packet_received` and got `on_train_changed_state`; it read `helpers.game_version` and got `LuaForce.object_name`, so the engine-floor gate parsed `"0.0.0"`, concluded it was below its own floor, and correctly went **inert**. The mod loaded, ran, logged and ticked. **One log line about a version was the entire symptom of a mod calling the wrong half of the API.**

Note what this is *not*: it is not `fkipc` being wrong, and its floor is still on the ENGINE (see the run-time-floor bullet above). It is two binding generations meeting in one wasm.

### The stamp

`gen-bindings` emits, into every generated binding set, **one exported function whose name carries the version**:

```go
//go:wasmexport fk_api_pin_2_0_77          // guest/go/fkapi/fkapi.go
func fkAPIPin() {}
```
```rust
#[no_mangle]                                // guest/rust/fkapi/src/api.rs
pub extern "C" fn fk_api_pin_2_0_77() {}
```

`attachAPI` reads it out of the module's export section and refuses the package when it is not the pin being packaged, naming both versions, where the packaging one came from, and the two ways out. `internal/factorio.PinExport` builds the name for **both generators and the checker** — one function, because a checker that mangled differently from a generator would find no stamp and say nothing, which is the behaviour it exists to replace.

Four choices, each of which had a plausible alternative:

- **An export, not a call the `used.go` scan proves.** A call only exists in the module if something reaches it, and nothing in a binding set reaches a stamp: TinyGo runs `-opt=2` then `wasm-opt`, and the Rust release profile is `lto = true`, so a call-shaped stamp is deleted. An export is a **root** — the module's ABI surface, which no optimizer may drop. Measured in both toolchains, including out of a Rust `rlib` nothing references.
- **The name, not a returned constant.** A version is a string and a wasm result is a number, so a body would have to encode one. A name also needs no code analysis and survives any rewriting of the body.
- **Absent stamp ⇒ silence.** Bindings older than the stamp carry none, and so does a guest linking no generated bindings. Refusing those would break correct builds — including GA-pinned ones — to catch what cannot be proven. This is the opposite call from `api check`, which exits non-zero on an incomplete scan, and for the same reason: there the alternative is reporting a guest clean that it could not read, here it is refusing a build that is right.
- **Only when a table is actually attached.** A guest that calls no member, subscribes to no event and reads no define gets no table, and a table that does not exist cannot disagree with anything — the same line `compile` sits on.

It costs an existing save nothing: the stamp lives in the *bindings*, so a guest only acquires one by being rebuilt, and a rebuild moves the module hash — and therefore the build stamp — already.

**What it does not cover**, deliberately: a description **edited underneath a committed version directory** moves the ids while the version string stands still. That is `fklua lock --check`'s `api_sha256`, which is the right place for it — the lock is about the source tree, the stamp about the compiled artifact.

### `fklua gen-bindings --into DIR`

The supported way to repin a vendored checkout, and the remedy the refusal names:

```sh
fklua gen-bindings --into vendor/fklua            # at THIS project's pin
fklua gen-bindings --into vendor/fklua --check    # a standing gate
```

The pin and the language list come from **this** project's `fklua.toml`; the files land at `DIR/guest/go/fkapi/fkapi.go` and `DIR/guest/rust/fkapi/src/api.rs`. It writes **neither** the Rust crate scaffolding (`Cargo.toml`, `lib.rs` are static, say nothing about the pin, and belong to the vendored snapshot) **nor** a census (that is a fact about the checkout owning `api/`, which is not this project). `-o` and `--into` are mutually exclusive: `-o` names one file for one language, `--into` names a checkout for every language the manifest declares.

**A consumer's whole recipe**, which is one line per idea:

```sh
fklua gen-bindings                       # this project's own bindings
fklua gen-bindings --into vendor/fklua   # what fkipc actually imports
fklua lock
```

…and `--check` on the first two in CI. A resync restores upstream's committed file, so the second line is what every re-extract has to be followed by — and if it is forgotten, `fklua mod` now refuses instead of shipping.

### ...and the ABI SIGNATURE, which is the half the pin cannot reach

**The pin proves one DESCRIPTION. It cannot prove one GENERATION, and at one pin the ids move whenever the generator grows.** A member kind added, an operator's write half emitted, three global functions appended, a handle variant over an attribute: every one of those renumbers the table, and a wasm built against the bindings from before it and packaged with a fresh member table at the SAME pin passes the pin check, the lock check and every gate there is. Every id in it then resolves to a different member, silently wherever the kinds line up, with the first symptom in a player's game. Reported by BetterBeltBalancer as its FKLUA-GAPS item 18.

**`fk_api_sig_<12 hex>` is a second export beside the pin stamp**, and what it digests is the PACKAGED TABLE ITSELF: for every member its id, class, name, kind and both blocks' rendered layout; for every event its id, name, size and layout; the hook payload's layout; for every define its id and dotted path. Not the generated SOURCE, which differs between the two languages and would need three digests where the thing that must match is one. **Both languages carry the same name**, so a project with a Go guest and a Rust guest cannot have half of it stale, and `APISignature` is called by both generators and by the packager for `PinExport`'s own reason: two places computing one digest would disagree silently, and a checker computing a different one would find no match and stay quiet.

**A WARNING RATHER THAN A REFUSAL, and the asymmetry with the pin is deliberate.** The digest is conservative in the WRONG direction: a generator change that only APPENDS members leaves every existing id meaning exactly what it meant -- the three global functions were appended after every class precisely so that they would -- and a whole-table digest cannot tell that from a renumbering. Refusing would stop builds that are correct, which is what the pin's own silence-on-absent rule exists to avoid one step over, and what this repo's standing rule about a check whose repair cannot be run from the consumer's checkout points at. **The pin keeps refusing the case that is ALWAYS wrong; this names the case that MAY be**, on stderr, with both digests and the repair: regenerate and REBUILD THE GUEST.

**An absent stamp is silence**, exactly as an absent pin is. **And the lock hash was the other candidate and is the wrong instrument**: `bindings_sha256` answers whether the generated TREE matches what `fklua lock` last recorded, which is `lock --check`'s question, and the wasm is in neither -- an author who regenerated, re-locked and did not rebuild has a current lock and a stale wasm, which is precisely the reported defect.

*Enforced by `TestBothGeneratorsStampTheSameSignature`, `TestAGuestBuiltAgainstOtherBindingsIsWarnedAbout` (three arms: the current generation is silent, an older one is named, an absent stamp is silence, and all three still PACKAGE -- a warning that stopped the build would be a refusal wearing a warning's words), `TestTheSignatureIsStableAndVersionSpecific`, and `TestTheSignatureSeesALayoutChangeWithNoIdMovement`, which retypes `LuaGuiElement::style`'s write half and asserts the member count did not move -- the case an id-only digest would miss and the one this very round produced.*

## Moving the default pin

**Distilled from the two migrations this repo has actually performed** — 2.0.77 → 2.1.14 on 2026-08-06, and back to 2.0.77 on 2026-08-07 — rather than from what the change looks like it ought to involve. Both times the constant took about a minute and everything below it took the rest of the day, and both times something in step 4 was found by a reader rather than by a gate.

It is a **deliberate** change. A pin bump costs every existing save its guest heap (see the build-identity note above), so it is not something to do because a newer description happens to be committed.

**1. The constant.** `internal/factorio/api.go`'s `DefaultAPIVersion`. That is the only line: `DefaultFactorioVersion` is `majorMinor` of it, `internal/factorio`'s test `apiPath` follows it, and `cmd/fklua`'s no-manifest path reads it. Anything that spells a version a second time is a bug — the whole reason those are derivations is that two constants which must agree about one fact is this repo's most-repeated failure shape.

The description must already be committed under `api/<version>/runtime-api.json`; `fklua api pull <version>` first if it is not.

**2. Regenerate, with `--lang=all`.**

```sh
go build -o bin/fklua ./cmd/fklua      # the constant is compiled in
./bin/fklua gen-bindings --lang=all
./bin/fklua gen-bindings --check
```

One command writes all three things that have to move together: `guest/go/fkapi`, the whole `guest/rust/fkapi` crate, and `api/<version>/census.json` — the last of those **for every description this checkout owns, not only the one being pinned**. A member id is a dense sorted index per version, so bindings from one description against a table from another call the wrong member silently, in a lockstep game — half a regeneration is worse than none.

**Half a regeneration is now REFUSED rather than silent**, because the pin stamp travels with the bindings: a guest built against whichever half did not move is turned away by `fklua mod` naming both versions. That is a backstop for the language you forgot, not a substitute for `--lang=all` — nothing catches it until somebody packages a guest.

**Say `--lang=all` rather than relying on the default.** With no `fklua.toml` in the working directory the default already IS `all`, so the bare command happens to be right here; run it one directory over in a Go-only mod project and it picks up that project's `lang` and leaves the Rust crate a version behind, which `--check` then reports as a codegen failure. Being explicit costs eight characters. **The census pass ignores `--lang` entirely** and always counts both backends, which is what makes `rust_members_bound` meaningful in a run that emitted no Rust.

**Read the `census moved:` block gen-bindings prints.** It is the review artifact for the whole change, and it is the only place a shape the generators newly cannot express shows up as a number rather than as nothing. It is printed per version now, headed `census moved (<version>):`.

**3. The census is no longer the file that goes stale invisibly, and it was for two milestones.** A census is written by whatever generation last ran against its description, and until 2026-08-24 the only generation that ever ran was the DEFAULT PIN's — so every other committed version's census was a snapshot of whichever day somebody last pinned it, and the generators gaining a row left all of them behind at once with nothing saying so. The 2026-08-07 revert found 2.0.77's census eight fields behind and treated that as a step of the recipe; that was the same defect seen from inside, and writing it down as a thing to remember is what let it recur.

**What it cost is downstream and it cost a whole pin move.** `gen-bindings --check` compares the census it would take against the committed one, and that check runs in a MOD PROJECT too. BetterBeltBalancer moved its pin to the committed 2.1.14 description the day the index-assign member kind added `index_setter_members`, and failed the check on a file it could not write — the write half refuses to write into the compiler, by design and correctly — while the suggested command, run in this checkout, would have regenerated 2.0.77's bindings and left 2.1.14's census exactly where it was. **No invocation of any command in any directory could make that check pass.** The pin move was reverted (BetterBeltBalancer, gap 24).

Two changes, and neither is a step to remember:

- **`gen-bindings` takes a census of every description this checkout owns**, whatever pin it was invoked at, and `--check` gates every one of them and names all the stale versions in one refusal. So a generator row that moves three versions' numbers moves three files in the round that added it. There is deliberately **no `fklua census` subcommand**: a second command writing the same file is the split `internal/factorio/census.go`'s own header argues against, and the repair for a stale sibling is the command a maintainer was going to run anyway.
- **A mod project's `--check` does not fail on it.** Nothing downstream READS a census — not `mod`, not `lock`, not either generator — so it is an FkLua-internal consistency artifact and a mod's gate has no business failing on one. It says so at notice level instead, naming the checkout and the command, which is the one place a downstream author learns the toolchain is behind its own numbers.

`TestEveryCommittedDescriptionHasACurrentCensus` is the standing gate in `go test`; it reported 2.1.14 four counts behind and 2.1.12 with **no census at all** — a pulled description used to arrive without one, and 2.1.12 had sat committed and censusless since the day it was pulled. `TestTheCensusMemberArithmeticCloses` and `TestBothBackendsBindTheSameMembers` still gate the shape of the result, and the CLI tests in `cmd/fklua` gate the three behaviours above.

**One consequence for the regeneration bot**, which is where the cost of this lands: `gen-bindings` now reads the description the bot has just pulled, so a release the generators cannot absorb turns that step red where before it was untouched. It is `continue-on-error` with its outcome folded into the draft condition, for the same reason the test step always was — that failure is the interesting one and the PR should carry it rather than be blocked by it. The compensation is that a pulled version now arrives WITH its census, which is what 2.1.12 did not.

**4. The count-bearing prose, file by file.** These are the numbers that are written down somewhere a person reads, and a build cannot check any of them. Take each from the regenerated `census.json` — never re-derive one by hand, and never carry one across from the other pin:

| where | what |
|---|---|
| `README.md`, "What a guest can actually do" | members bound/total, event payload structs, inherited forwarders, defines accessors, class operators, `Into` variants |
| `README.md`, the sample build output | `API <version>: N members, pruned from M` |
| `README.md`, the pruning bullet | the full member table's size |
| `README.md`, the fkipc wiring | how many event descriptors the scan prunes |
| `CLAUDE.md`, "Host ABI and bindings" | the same six numbers as the README's first row |
| `CLAUDE.md`, the paragraph that says which pin those counts are | rewrite it to describe the pin as it now IS; the previous migration's delta list is history and stays |
| `CLAUDE.md`, deliverables table, `bindings` row | bound and deferred |
| `agents/abi.md`, the status header and the census table | bound/skipped/deferred, and everything derived |
| `agents/abi.md`, the packaged-table sizes | full and pruned bytes, both per-pin |
| `agents/versioning.md`, the `docs` example | member count and markdown size |
| `agents/guests.md` | the bindings-compile test's member count |
| `agents/ipc.md` | the event-descriptor count the pruning scan works over |

**HISTORY STAYS HISTORY.** A section describing what a previous migration measured is correct about the past and must not be rewritten to the new numbers; what has to change is any sentence claiming a number is what the repo is like NOW. The two are easy to tell apart by tense and hard to tell apart by grep.

**5. `factorio_version`, which is the axis the pin is not.** `info.json`'s series defaults to `majorMinor(DefaultAPIVersion)`, and moving the pin across a major.minor boundary moves it. A 2.1 engine REFUSES a mod declaring `2.0` outright — *"Incompatible Factorio version (current: 2.1, required: 2.0)"*, at game start, before a line of the mod runs — so if the new default and the installed engine disagree, **every in-game gate breaks in a way that reads like a broken gate**. That is what `--factorio-version` and `[mod] factorio_version` are for, and `scripts/lib-engine.sh` is where the scripts get the installed series; nothing under `scripts/` should ever hard-code it. The hand-written probe mods under `testdata/` are stamped on copy by the same helper.

**6. The gates, in this order**, because each is cheap relative to the next:

```sh
gofmt -l . && go vet ./...
make test                                    # sdk/go and cargo legs included
./bin/fklua gen-bindings --check
./bin/fklua spectest --opt=3                 # bindings moved; run the wide net
./bin/fklua spectest --opt=3 --gc=collected
./bin/fklua spectest --nan=exact --opt=3
(cd guest/rust && cargo test -p fkipc -p fkdata &&
   cargo build --target wasm32-unknown-unknown --workspace)
```

...and then **in game**, which is the half nothing above reaches: `scripts/run-guest.sh`, `GUEST=gcsave ./scripts/run-guest.sh`, `scripts/run-roundtrip.sh` (whose **migrate leg packages one wasm at two pins**, so a pin move changes what that leg is comparing), and the IPC gates if the installed engine clears fkipc's floor.

**Expect host-side tests to fail for a reason that is not a defect.** A handful assert properties of a SHAPE that exists in one description — the `nil`-typed concept, a three-level nested container, the class-operator table. They pass at whichever pin happens to have the shape and fail at the other, which is a coupling rather than a property. The fix is for a shape test to name its own description: `internal/factorio`'s `loadShapeAPI` and `shapeAPIVersion` exist for that, and `operatorsByVersion` is the per-pin table for the one set that really did move between descriptions.

**The 2.0.77 → 2.1.24 move found five such couplings, and each was a NUMBER written into a test rather than a shape.** A dispatch test hard-coded a 4-byte argument for `remove_section` (2.1 types the index as `LogisticSectionIndex`, a `uint8`); the index-verdict gate called `LuaFluidBox`'s row stale because 2.1 retired its operator, though a project pinned to 2.0.77 still reads it; the index-assign test needed that same operator; the multi-return test expected 13 (2.1.24 has 14); the docs test expected `add`'s 21 variant groups (22). Each now DERIVES its number from the description, or, where the shape exists in one description only, names that description, which is the cure step 6 already prescribes. And `internal/guest`'s `api check` fixture needed a member the new default has and 2.1.12 lacks, which its own failure message said in as many words.

**The 2.1.24 → 2.1.28 move found none**: one new `operatorsByVersion` row and the prose above, and every other host-side test passed on the regenerated bindings.

**7. And when GA itself moves to 2.1.x**, this whole recipe applies and **fkipc needs nothing**. It did on 2026-11-05, when 2.1.24 became the stable release, and the pin followed it. Its floor is on the ENGINE and is read from `helpers.game_version` at run time; it has never been a statement about the pin, and `MinEngineVersion` does not move because a description did.

## Moving the current 2.1.x, which is NOT moving the default pin

**A much smaller migration than the one above, and the one this repo actually performs often**: the default stays at GA and a newer 2.1.x becomes the description the project OFFERS as "2.1.x" and the one a shape test names. Distilled from 2.1.14 → 2.1.16 on 2026-08-24. **Since GA moved to the 2.1 series on 2026-11-05, a newer STABLE 2.1.x is a default-pin move (step 7 above) rather than this**; this section is what a newer BETA is, a release published ahead of stable, until stable reaches it. The role it moves (the offered version and `shapeAPIVersion`) is the newest description committed, whichever release that is.

Almost nothing that makes a pin move expensive applies. `DefaultAPIVersion` does not change, no committed binding is regenerated, no guest loses its heap, no `info.json` series moves, and no downstream project is affected unless it chose to pin. What moves is a **role**: which committed description a reader is pointed at, and which one the tests that are about a 2.1 SHAPE load.

**1. Pull it, and the census arrives with it.** `fklua api pull --from-install` when the engine is already on that Betas branch, `fklua api pull <version>` otherwise. `gen-bindings` takes a census of every description this checkout owns (step 3 above), so the pair lands together and `--check` gates it.

**2. Move the role and nothing else.** The whole list, as of this migration:

| where | what carries the role |
|---|---|
| `docs/factorio-api.md`, the 2.1.x bullet | the `api = "<v>"` offer, the bound/total member counts, the event count, the Steam Betas entry |
| `CLAUDE.md`, the default-pin paragraph | the same `api = "<v>"` offer |
| `CLAUDE.md`, the pin-versus-engine paragraph and Operations | which engine is installed, its build number, its class count |
| `agents/abi.md`, the status header | the newest 2.1's bound-of-total |
| `agents/versioning.md`, the default-pin bullet | which engine this machine's in-game gates run on |
| `internal/factorio/api.go` | the `api = "<v>"` offer in `DefaultAPIVersion`'s comment, and `Members()`' example count |
| `internal/factorio/mod.go` | which engine the in-game gates run on |
| `internal/factorio/api_test.go` | `shapeAPIVersion` — the NEWEST 2.1, so a shape Factorio stops publishing cannot hide behind a version nobody ships |
| `internal/factorio/operator_test.go` | one new row in `operatorsByVersion` |
| `scripts/lib-engine.sh` | the sample `--version` line, and the doc examples of what the derivations print |

**Take every count from the new `census.json`**, never by hand and never carried across from another description. `agents/abi.md`'s packaged-table sizes are the exception and are deliberately not on this list: they name the pin they were measured at, which makes them measurements rather than claims.

**3. HISTORY STAYS HISTORY, and here it bites harder than it does for a pin move**, because most 2.1.x mentions in this repo are measurements — the fkipc probe matrix, the gc tail runs, the graphical single-player tick census, "measured at pin X against bindings at Y", the two pin moves themselves. Every one names the version it was taken at and is correct forever. **The test is the tense**: a sentence saying what something IS moves, a sentence saying what something MEASURED does not.

**4. fkipc's floor does not move**, for the reason step 7 above gives, and neither do the host-side fixtures that stand an engine at it. `MinEngineVersion` is 2.1.14 because that is where the headless `recv_udp` abort was measured to stop; a newer engine clearing it is what the floor is for.

**5. An enumeration of committed descriptions is the thing that actually rots.** Several comments listed "2.0.77, 2.1.12 and 2.1.14" to make a claim about all of them, and a fourth description made every one of those quietly incomplete. Where the claim is really about a series, say the series — "every 2.1.x description", "any description committed here" — so the next pull does not need to find them all again.

**6. The gates are the ordinary ones, plus the game**, because a move like this usually means the ENGINE moved too: `make lint`, `make test`, `gen-bindings --check`, and then `run-guest.sh` in both languages and at `GUEST=api` and `GUEST=gcsave`, `run-roundtrip.sh`, the IPC gates if the new engine clears the floor, and `run-datastage.sh`, which on an engine with no golden prints the pair to append. Read the dumps before appending it (determinism, Go against Rust, and that the flipped row moves only the field it should), then say which engines have a pair in `agents/datastage.md`'s golden bullet and in CLAUDE.md's data-stage row.

## The regeneration bot — **built**

`.github/workflows/api-regen.yml`, weekly. Polls for a release newer than anything committed and, when it finds one, opens a PR carrying the pulled JSON, regenerated bindings for every language, a regenerated census, and the classified diff as the PR body.

Three choices worth knowing:

- **It stops early when nothing is new**, so a quiet week costs one HTTP request and no PR noise.
- **A failing test suite makes the PR a DRAFT rather than blocking it.** The suite runs against the old pin, so red means the generators could not absorb the new description — which is the interesting failure and the one a human most needs to see, not a reason to hide the PR.
- **It is the only job whose test input comes from the network**, and it reaches for one exactly once. Nothing is ever built against the network: the JSON lands in the tree first, which is the same reason `api pull` is a separate command. Its Test step provisions toolchain the way ci.yml's `go` job does (the Rust wasm target, the SHA-pinned Lua tarball the oracle builds from), which is not input.

**It had never run to completion, and both reasons were in the shell rather than in anything Go builds.** Every scheduled run from the day `api list` grew its legend line died in the second step, and the failure arrived as an email rather than as a red mark on anything a person passes on the way to work.

- **A human-facing table is not a data interface, and it looks exactly like one.** The bot read the pin with `api list | awk '/^\*/ {print $2}'`, which matches the starred row and also the legend printed under the table — so it wrote two lines into `$GITHUB_OUTPUT` and GitHub answered `Invalid format 'is'`. The legend was a presentation change and could not have known it was editing an interface. `api list --current` is the machine-readable half now: one line, no decoration, and the table is free to grow a column or a footnote.
- **`git diff` cannot see a new version, because a new version arrives as an UNTRACKED directory.** The gate that stops the bot when nothing is new asked `git diff --quiet -- api/`, and git diff does not report untracked files — so the one gate whose whole job is to notice a new release was structurally unable to see one, and would have reported "nothing to do" and exited GREEN on exactly the week the bot exists for. That is this repo's *a skipped gate reads exactly like a pass*, one step further out than the two instances already recorded. It reads `git status --porcelain` now — which is also where the pulled version's number comes from, replacing "the highest directory on disk", so the two cannot disagree and a hand-dispatched older version is no longer diffed under somebody else's number.

Both are TEXT properties and neither is reachable by building anything, so `TestTheRegenBotDoesNotReadTheHumanTableOrAskGitDiffForANewDirectory` reads the workflow file itself and was confirmed to fail against both pre-fix lines.

**And when it first ran to completion, its draft flag could not mean what it says.** The repository refused the Actions token permission to open a PR until 2026-10-19 (a repository setting: every week with a release failed at the last step after pushing its branch), and the first PR it then opened, for 2.1.22, was a draft. Nothing in 2.1.22 caused that: the Test step ran bare `go test ./...` on a runner with no `bin/lua52f`, no wasm32 Rust target and no `FKLUA_NO_GUEST_TOOLCHAIN` declaration, so `TestTheOracleIsBuilt`, `TestTheRustToolchainIsAvailable` and `TestTheGuestToolchainIsAvailable` failed on every run and every PR would have been a draft. A flag that is always set is a gate that cannot fail, read from the other side. The step is `make test` now, the repo's own entry point, with the Rust target installed before it and the TinyGo absence declared in its `env:`, mirroring ci.yml's `go` job; `TestTheRegenBotsTestStepCanPassOnItsRunner` reads both workflow files and was confirmed to fail with each of the three removed.

**And the diff in that PR answered the wrong question.** The Classify step diffed the pulled version against `api list --current`, the default pin. That is a PIN-MOVE question, "what would moving the default to this version cost", and it was the same question as "what changed in this release" only while every release was a 2.0.x patch. With 2.1.x shipping beside a 2.0.77 pin, 2.1.22's PR listed **295 breaking entries, nearly all of them the 2.0-to-2.1 gap known since 2.1.12 landed, against 51 from 2.1.20**, and the reviewer this workflow describes reads that list and nothing else. `fklua api list --diff-base VERSION` is the machine-readable answer: the newest committed description OLDER than VERSION, compared as three numbers rather than as strings (a string sort puts 2.1.10 before 2.1.9), skipping VERSION itself because the bot asks after the pull has written it, and falling back to the pin only when nothing older is committed. It deliberately crosses series rather than falling back to the pin for the first release of one: Factorio's series are contiguous in version order, so a 2.2.0 diffs against the newest 2.1, which is what changed in it, where the pin would bring the 2.0-to-2.1 gap back a third time. *Enforced by `TestAPIListDiffBaseNamesThePreviousRelease`, red against a string comparison and against a base that may equal VERSION, and `TestTheRegenBotDiffsAgainstThePreviousReleaseNotThePin`, red against the workflow put back to the pin.*

Two things about the PRs it opens are worth knowing before reviewing one. **ci.yml does not run on them**: a PR created with the built-in Actions token raises no further workflow runs, so the bot's own Test step is the only suite that has seen the change unless somebody closes and reopens the PR. And **a draft is set at creation only**, so a PR the bot updates in a later week keeps whatever draft state it was opened with.

## `fklua docs` — **built**

```sh
fklua docs --lang go   -o docs/     # 4955 members, ~1.1 MB of markdown at the 2.1.28 pin
fklua docs --lang rust -o docs/
```

Rendered from the **same `Report` and the same `Names` map** the generator produced, which is the entire design. Documentation built by a second walk of the JSON can disagree with the bindings and eventually would; here a member appears in the docs exactly when it was emitted, and under the name it was emitted as. `TestDocsNameExactlyWhatTheBindingsBind` asserts that rather than trusting the arrangement.

Two things it does that a straight dump would not:

- **A deferred member is absent from the docs.** Documenting something a guest cannot call is worse than omitting it — an author would write the call and find out later. The skip census is reported instead, under *Not bound*, so someone hunting a missing member learns it was skipped rather than never in the API.
- **Factorio's own `[label](runtime:Foo)` markup is stripped to the label.** It is not markdown any renderer here understands, and a dead link in every other description would be noise at 700 KB.

## Not built

Nothing in M9. What the plan lists beyond this — `--api` selection for `gen-bindings`, and C in `--lang` — belongs to M11 with the C guest.
