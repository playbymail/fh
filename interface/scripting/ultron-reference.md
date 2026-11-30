# Far Horizons scripting engine — verb reference

Reference for an agent (Ultron or the GM) that queries Far Horizons game state
through the embedded Starlark scripting engine. It describes every verb, its
arguments, its return value, and the conditions under which it fails.

The engine is **read-only**: there is no verb that changes game state. A script
reads state and writes its findings to standard output with `print`.

## How a script is run

A script is a Starlark file executed by an engine's `script` subcommand:

```
fhc script --data-root=<dir> ( --gm | --species=<id> ) <file.star>
fh  script --data-root=<dir> ( --gm | --species=<id> ) <file.star>
```

- `--data-root=<dir>` — the directory holding the game's turn folders.
- `--gm` or `--species=<id>` — exactly one, mutually exclusive; sets the scope
  (see [Scope](#scope)). Use the `--opt=value` form; space-separated values are
  rejected.
- `<file.star>` — the script to run.

The script's standard output (everything it `print`s) is the script's result.
An error (including one raised by a verb) aborts the script and the command
exits non-zero; see [Errors](#errors).

## Model

A game is a sequence of **turns** numbered `1, 2, 3, …` (turn 0 is the pre-game
setup and is not addressable). Each turn has a status:

- `"pending"` — orders are open; the turn has not been resolved.
- `"resolved"` — the turn has been run; reports exist.

The **current turn** is the highest-numbered turn. Each turn holds per-species
data: the orders submitted for that turn, the report produced when it resolved,
and the species' statistics.

A **species** is identified by a positive integer id (`1`, `2`, …).

## Scope

Scope is fixed at invocation and cannot be changed from within the script.

| Scope | Flag | Species the script may read |
|---|---|---|
| GM | `--gm` | every species |
| Player | `--species=<id>` | only species `<id>` |

Galaxy-level verbs (`fh.current_turn`, `fh.turn_status`) are unaffected by scope.
Per-species verbs (`fh.orders`, `fh.report`, `fh.species_stats`) take an optional
`species` argument that is resolved against the scope:

- **Player scope.** The species is fixed to the caller's own id. Omit the
  argument (it is implied) or pass the caller's own id; passing any other id
  fails.
- **GM scope.** There is no implied species, so `fh.orders` and `fh.report`
  **require** a `species` argument. `fh.species_stats` may omit it to retrieve
  every species at once.

## Verbs

All verbs live in the predeclared `fh` module. In the signatures below,
`species=None` marks an optional argument; it may be passed positionally or by
keyword (`fh.orders(3, species = 8)`).

---

### `fh.current_turn()`

Returns the current (highest-numbered) turn.

- **Arguments:** none.
- **Returns:** `int` — the current turn number (≥ 1).
- **Fails when:** the game has no turns yet.

```python
n = fh.current_turn()  # e.g. 3
```

---

### `fh.turn_status(turn)`

Returns whether a turn has been resolved.

- **Arguments:** `turn` (`int`) — the turn to query.
- **Returns:** `str` — `"resolved"` or `"pending"`.
- **Fails when:** `turn` does not exist.

```python
st = fh.turn_status(3)  # "pending" or "resolved"
if st == "resolved":
    pass  # the report for turn 3 is available
```

---

### `fh.orders(turn, species=None)`

Returns the entire orders file submitted for a species in a turn.

- **Arguments:**
  - `turn` (`int`) — the turn to query.
  - `species` (`int`, optional) — see [Scope](#scope). Required under `--gm`.
- **Returns:** `str` — the full contents of the orders file, **or** `None`
  when no orders were submitted for that species and turn.
- **Fails when:** `species` is not visible in the current scope; or (`--gm`) no
  `species` was given.

```python
# Player scope: own species implied.
ord = fh.orders(3)
if ord == None:
    print("no orders submitted for turn 3")
else:
    print(ord)

# GM scope: species required.
ord8 = fh.orders(3, 8)
```

---

### `fh.report(turn, species=None)`

Returns the entire turn report for a species.

- **Arguments:**
  - `turn` (`int`) — the turn to query.
  - `species` (`int`, optional) — see [Scope](#scope). Required under `--gm`.
- **Returns:** `str` — the full contents of the report.
- **Fails when:** `turn` is not `"resolved"`; or no report exists for that
  species; or `species` is not visible in the current scope; or (`--gm`) no
  `species` was given.

Check `fh.turn_status(turn)` first to avoid the unresolved-turn failure.

```python
if fh.turn_status(3) == "resolved":
    print(fh.report(3))  # player scope: own species

# GM scope:
print(fh.report(3, 8))
```

---

### `fh.species_stats(turn, species=None)`

Returns a species' statistics for a turn, computed on demand.

- **Arguments:**
  - `turn` (`int`) — the turn to query.
  - `species` (`int`, optional) — see [Scope](#scope).
- **Returns:**
  - With a species (always the case under player scope): a single
    [stats struct](#stats-struct).
  - Under `--gm` **with `species` omitted**: a list of stats structs, one per
    species, ordered by ascending species id.
- **Fails when:** `turn` does not exist; `species` is out of range or not present
  in that turn; or `species` is not visible in the current scope.

```python
# Single species (player scope, or GM with an id).
s = fh.species_stats(3)
print(s.name, s.total_production, s.tech.MI)

# All species (GM scope, id omitted).
for s in fh.species_stats(3):
    print(s.species, s.name, s.econ_units)
```

#### Stats struct

Each stats struct is immutable and has these fields (read with `s.field`):

| Field | Type | Meaning |
|---|---|---|
| `species` | int | species id |
| `name` | str | species name |
| `tech` | struct | tech levels as fields `MI`, `MA`, `ML`, `GV`, `LS`, `BI` (each an int), e.g. `s.tech.MI` |
| `total_production` | int | total production across all colonies |
| `num_planets` | int | number of populated planets |
| `num_ships` | int | number of completed ships |
| `num_shipyards` | int | number of shipyards |
| `offensive_power` | int | total offensive power |
| `defensive_power` | int | total defensive power |
| `econ_units` | int | banked economic units |

The `tech` keys are the six Far Horizons technologies: Mining (`MI`),
Manufacturing (`MA`), Military (`ML`), Gravitics (`GV`), Life Support (`LS`),
Biology (`BI`).

## Errors

A verb reports a failure by raising an error. Starlark has no `try`/`except`:
an error always aborts the script, and the command exits with a non-zero status,
printing a traceback to standard error. A script can also stop itself with
`fail("message")`.

Because errors cannot be caught, check before calling a verb that can fail:

```python
if fh.turn_status(3) == "resolved":
    print(fh.report(3, 8))
else:
    print("turn 3 is not resolved yet")
```

Note the distinction:

- `fh.orders` returns `None` (not an error) when no orders exist — a normal,
  expected absence.
- `fh.report` raises an error when the turn is unresolved or the report is
  missing — querying a report that cannot exist is treated as a fault.

## Language

Scripts are [Starlark](https://github.com/google/starlark-go/blob/master/doc/spec.md),
a Python dialect. These are enabled on top of standard Starlark: top-level
`if`/`for`/`while`, `while` loops, recursion, reassigning top-level names, and
the `set` builtin.

Things Python programmers commonly reach for that Starlark does **not** have:
`try`/`except`, `class`, `import`, `with`, f-strings (use `"%d" % n` or
`"{}".format(n)`), `is` (use `==`), and chained comparisons (`a < b < c`).
Strings are not iterable directly; use `s.elems()`.

A script may execute at most 100,000,000 steps; a script that exceeds this
(for example, an infinite loop) fails with a "too many steps" error.

## Sandbox

The script can use the Starlark builtins (`print`, `len`, `range`, `str`,
`int`, `sorted`, `enumerate`, `fail`, …) and three predeclared modules: `fh`
(the verbs above), `math` (deterministic math functions such as `math.floor`),
and `json` (`json.encode`, `json.decode`, `json.indent`) for emitting structured
results.

There is no filesystem, operating-system, clock, or randomness facility, and
`load()` is disabled. A script cannot touch the filesystem or the operating
system; its only access to game data is through the `fh` verbs.

## Determinism

The verbs are read-only and do not draw from the game's random number generator,
and Starlark iterates dicts in insertion order, so running the same script
against the same game state always produces the same output. The GM
all-species form of `fh.species_stats` is ordered by ascending species id, so
its output is stable.
