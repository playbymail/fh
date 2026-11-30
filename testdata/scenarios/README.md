# Hand-written-order scenarios

Each directory holds the order files of one scenario.
A scenario runs from the post-setup state for one or more turns (each turn is locations, combat, pre-departure, jump, production, post-arrival, locations again, `combat --strike`, finish and report), through the C engine (`testdata/cref/generate.sh`) and through `fhc` (`internal/game/scenario_test.go`), and every file the two write must match byte for byte.
`fh`'s report gates run the same scenarios (`scenarios` in `internal/engine/phase_snapshots_test.go`).

| Scenario | Turns | What it is for |
|---|---|---|
| `build` | 1 | BUILD of items and ships |
| `jump` | 2 | a plain JUMP |
| `transfer` | 2 | a TRANSFER each way |
| `combat` | 3 | one deep-space battle (#67 lists what combat still needs) |
| `orders-predeparture` | 4 | BASE DEEP DESTROY DISBAND INSTALL LAND NAME ORBIT REPAIR SCAN UNLOAD |
| `orders-jump` | 4 | JUMP MOVE PJUMP VISITED WORMHOLE, and ships that withdraw from combat |
| `orders-production` | 5 | AMBUSH BUILD CONTINUE DEVELOP ESTIMATE HIDE IBUILD ICONTINUE INTERCEPT PRODUCTION RECYCLE RESEARCH SHIPYARD UPGRADE, and interception |
| `orders-postarrival` | 4 | ALLY ENEMY NEUTRAL MESSAGE SEND TEACH TELESCOPE TERRAFORM AUTO |
| `orders-transfer` | 3 | TRANSFER between planets, ships and starbases |
| `orders-hightech` | 5 | the success paths that need high tech levels: BASE REPAIR TELESCOPE TERRAFORM PJUMP IBUILD ICONTINUE, fail-safe jumps |
| `orders-nonewline` | 2 | order files whose last line has no trailing newline, and a line longer than the 1023 bytes `readln` takes at a time (#71) |
| `combat-orders` | 4 | the combat order loop: every refusal, and BATTLE ENGAGE (options 0–4) ATTACK HIJACK HIDE TARGET SUMMARY WITHDRAW HAVEN (#67) |

The `orders-*` scenarios are the order-command coverage scenarios of #59; the `combat-*` scenarios are the combat coverage scenarios of #67.
The comment on each one's test in `internal/game/scenario_test.go` says what each turn does.

## Layout

- `<name>/sp01.ord` … `sp04.ord`: a one-turn scenario.
- `<name>/t<K>/sp01.ord` … `sp04.ord`: turn K of a longer scenario.
  Every species needs a file every turn.
- `<name>/setup.txt` (optional): `fh update` commands applied to the post-setup state before turn 1, one argument list per line, for example `update species 1 ma 60`.
  Blank lines and lines that start with `#` are skipped.
  `orders-hightech` and `combat-orders` have one.

The `orders-nonewline` files end without a newline on purpose (all but `t2/sp04.ord`, which holds the long line).
Keep it that way when you edit them; `TestOrdersNoNewlineScenarioMatchesC` fails if a newline is added.

## Adding or changing a scenario

1. Write the order files, then run `tools/try-scenario.sh <name>`.
   It runs the scenario through both engines under `tmp/scenarios/<name>/`, lists the files that differ, and prints the coverage the scenario gives each order command.
2. Read the reports in `tmp/scenarios/<name>/c/` to check that each order did what you meant.
3. Add a `run_scenario_multi` line to `testdata/cref/generate.sh`, a test to `internal/game/scenario_test.go`, an entry to `scenarios` in `internal/engine/phase_snapshots_test.go`, and a row to the table above.
4. Run `make golden-ref`, then the checks in `WORKFLOW.md`.
5. Run `tools/order-coverage.sh` and update the figures below.

If the two engines differ, the scenario has found a bug: fix `fhc` to match C, or report the C bug.
Do not edit the orders to hide it unless the C result cannot be pinned.

Results depend on the random sequence, which depends on the order of orders within a turn.
Reordering jump orders changes which ships mis-jump; reordering other orders can change telescope detections and combat.

## Coverage

Statement coverage of each order command in `internal/game`, from `tools/order-coverage.sh` on 2026-11-29 with every scenario above.
Before the `orders-*` scenarios, 32 of these 36 commands had none, and the package as a whole had 34.4%; it now has 62.1%.

| Command | Coverage | Not reached |
|---|---|---|
| ALLY | 95.7% | the "all species" log line, which ALLY cannot produce |
| AMBUSH | 87.5% | besieged planet |
| BASE | 94.8% | source ship forced to jump in combat; two stars sharing x and y |
| BUILD, CONTINUE, IBUILD, ICONTINUE | 79.6% | every siege branch; the 100-ships-a-turn limit |
| DEEP | 88.9% | ship forced to jump in combat |
| DESTROY | 86.7% | first-pass message |
| DEVELOP | 89.0% | bombed home planet; resort colony |
| DISBAND | 84.0% | besieged planet |
| ENEMY | 100.0% | |
| ESTIMATE | 87.7% | first-pass message |
| HIDE | 68.4% | resort colony; besieged planet; a mining colony short of economic units |
| INSTALL | 93.7% | bombed home planet |
| INTERCEPT | 80.0% | besieged planet; one species with planets in two systems |
| JUMP, PJUMP | 94.8% | ship forced to jump in combat; a ship aged 50 or more |
| LAND | 73.2% | the besieged-planet block; ship forced to jump in combat |
| MESSAGE | 91.3% | first-pass returns |
| MOVE | 93.2% | salvage of a disbanded colony |
| NAME | 94.9% | out of memory |
| NEUTRAL | 100.0% | |
| ORBIT | 93.8% | ship forced to jump in combat |
| PRODUCTION | 33.9% | riots; resort colony; the whole siege and assimilation block, about two thirds of the function |
| RECYCLE | 100.0% | |
| REPAIR | 98.8% | two clamps that cannot happen |
| RESEARCH | 94.9% | a tech at level zero |
| SCAN | 70.0% | ship forced to jump in combat; first pass; test mode |
| SEND | 95.8% | first-pass return |
| SHIPYARD | 100.0% | |
| TEACH | 94.4% | first-pass return |
| TECH | 0.0% | everything: see below |
| TELESCOPE | 90.6% | resort and mining colonies in view; first-pass message |
| TERRAFORM | 100.0% | |
| TRANSFER | 78.5% | every siege branch; ship forced to jump in combat; see below |
| UNLOAD | 88.6% | bombed home planet; ship forced to jump in combat |
| UPGRADE | 100.0% | |
| VISITED | 100.0% | |
| WORMHOLE | 93.9% | salvage of a disbanded colony |
| `handle_intercept` | 95.1% | species not in memory |

What is left needs combat first: sieges, bombed home planets and forced jumps.
Those belong to the combat scenarios of #67.
"First pass" branches run only when the GM gives a phase the `-p` option, which no test does.

### Combat

The combat phase has no order commands of its own, so #67 tracks it by function.
Figures from `tools/order-coverage.sh` on 2026-11-30, after `combat-orders`:

| Function | Coverage | Not reached |
|---|---|---|
| `bad_argument`, `bad_coordinates`, `bad_species`, `battle_error` | 100.0% | |
| `combat` (order loop and driver) | 83.1% | the strike phase; hidden and colony planets of a species that gave no orders; betrayal; the GM prompts |
| `do_battle` | 75.2% | ambush; bombardment, germ warfare and siege |
| `do_round` | 69.4% | |
| `fighting_params` | 79.7% | |
| `withdrawal_check` | 91.2% | |
| `disbanded_species_ship` | 62.5% | |
| `forced_jump_units_used` | 8.3% | FJ and FM units |
| `auto_enemy`, `do_ambush`, `do_bombardment`, `do_germ_warfare`, `do_siege` | 0.0% | everything |

Lines of the order loop that no scenario can reach: the loop that gives a species with a `BATTLE` and no `ENGAGE` its default (the `BATTLE` order has already stored defense-in-place as its first option), the "SP abbreviation omitted" branch for a digit, and the `MAX_BATTLES` and "Too many enemies" exits.

Things no scenario can cover:

- **TECH** has no coverage and cannot have any.
  The call to `do_TECH_command` is commented out in `postarrival.c`, so a TECH order is refused as "Invalid post-arrival command".
- **"Destination planet must be populated for post-arrival TRANSFERs"** cannot happen: neither engine ever sets `post_arrival_phase`.

Quirks of the C engine that the scenarios pin, the same in `fhc`:

- A ship that withdrew from combat is jumped to its haven at the end of its species' jump orders. If the orders file has no JUMPS section, the jump is logged but not saved (`orders-jump`, turn 4).
- A message line that reads `start production` makes the production phase start there, because its search for the section does not skip message text (`orders-postarrival`, turn 2).
- A refused `PRODUCTION` order leaves the engine in production on whichever planet its name search stopped at (`orders-production`, turns 1 and 3).
- DEEP's refusal for an unknown ship says "Invalid ship name in ORBIT command."
- `ATTACK` and `HIJACK` take a distorted species number only after `SP` (`ATTACK SP 45`); a bare `ATTACK 45` is refused as "Invalid species name!". The number of a species that does not exist is accepted if some species number up to `MAX_SPECIES` would distort to it, and attacks no one (`combat-orders`, turn 4).
- An `ATTACK` or `HIJACK` that names a species which is not in the battle sector is logged as given and then ignored (`combat-orders`, turn 4).
- A landed ship that was told to `HIDE` is left out of "Units present" but can still be fired on and hijacked (`combat-orders`, turn 4).
