# Game Master Manual for Far Horizons

This manual provides instructions for managing a Far Horizons game using the `fh` command-line tool.

## Setup

Before using the commands in this manual, ensure the `fh` executable is in your PATH or use the full path to the executable. Examples:

- Linux/macOS: `export PATH=$PATH:/path/to/fh/dist/local`
- Windows: `set PATH=%PATH%;C:\path\to\fh\dist\local`

Alternatively, you can use the full path to `fh` in each command (e.g., `/path/to/fh/dist/local/fh`).

## Create a new Game
Creating a game creates the game's folder, its `far-horizons.json` configuration and an empty data store.
It does not create a galaxy or add players.

To create a new game, run the following command:

```bash
fh create game --path GAMEDIR --id gamma
```

The command accepts the following flags:

| flag       | meaning                                        |          | default |
|------------|------------------------------------------------|----------|---------|
| path       | path to the game's folder                      | required |         |
| id         | identifier for the game                        | required |         |
| name       | name of the game                               | optional | the id  |
| store-type | how the game is stored: binary, json or sqlite | optional | binary  |
| force      | overwrite an existing game in the folder       | optional |         |

If the command completes successfully, you will have an empty game.

## Creating a New Galaxy

To create a new galaxy, follow these steps:

```bash
# Create a roomy galaxy with 18 potential homeworlds
fh create galaxy --path GAMEDIR --less-crowded --num-species=18

# Create home system templates
fh create home-system-templates --path GAMEDIR

# Create species from configuration (.cfg text or .json)
fh create species --path GAMEDIR --config=species.cfg --min-distance=6

# Display statistics and the turn number
fh stats --path GAMEDIR
fh turn --path GAMEDIR

# Close turn 0: write the setup reports and empty the event logs
fh close turn --path GAMEDIR
```

Each setup command takes `--seed` (default: the C engine's historical seed);
the same seed and options always create the same galaxy and species. `fh update species --path GAMEDIR N ma 50 eu 1000` changes a
species' tech levels (`mi ma ml gv ls bi`), banked economic units (`eu`),
home planet base (`hp`) or government type (`govt-type`).

Notes:
1. You are not allowed to create multiple galaxies in the same game database.
2. Specify the `--path` parameter if you're not in the game's folder.

## Running a Turn

To process a complete game turn:

```bash
# Display current turn number
fh turn

# Write default orders for every species without an sp0X.ord file; the
# note in --message (default: noorders.txt in the game's folder) is added
# to their logs. (On turn 1, run it after the first `fh run locations`.)
fh create orders

# Update locations and economic efficiency
fh run locations

# Process combat commands
fh run combat

# Execute pre-departure commands
fh run pre-departure

# Process jump commands
fh run jump

# Execute production commands
fh run production

# Execute post-arrival commands
fh run post-arrival

# Update locations again
fh run locations

# Process combat strikes
fh run combat --strike

# Finish turn processing
fh run finish

# Preview the turn reports (optional; changes nothing in the game)
fh create reports

# Close the turn: write the turn reports, then empty the event logs
# and the interspecies transactions for the next turn
fh close turn

# Display updated statistics
fh stats
```

Notes:
1. Specify the `--path` parameter if you're not in the game's folder.
2. The `run` commands read each species' orders from `sp01.ord`, `sp02.ord`, … in the game's folder; use `--orders DIR` to read them from another folder. A species without an order file runs with no orders.
3. `fh create locations` is another name for `fh run locations`, as the C engine calls it.
4. Each phase draws its random numbers from `--seed` (default `1924085713`).
5. `fh close turn` must end setup and every turn, before the next turn's `fh create orders`.
   A turn's event logs and interspecies transactions belong to that turn.
   If the turn is not closed, the next report repeats the old events, and the next finish phase acts on the old transactions again (siege and looting payments, assimilated colonies, messages).
   It writes the reports to `--out` (default: the current folder) before it empties anything, and the logs are kept nowhere else, so keep the reports it writes.
   `fh create reports` after it shows no event log.
   The C engine left this step to the gamemaster's `fhclean` script.

## Replaying a Turn

To re-run a whole turn from its inputs, without touching any game:

```bash
fh replay --state DIR [--orders DIR] [--seed N] [--out DIR]
```

`--state` is the game state at the start of the turn, in the form `fh import json` reads: a JSON store's game directory, or a copy of one.
Replay loads it into a scratch game, runs every phase listed under Running a Turn, and writes each species' `sp0X.rpt.tN` report to `--out` (default: the current folder).
Orders come from `--orders` (default: the state directory) and random numbers from `--seed`, as for `fh run`.
The same state, orders and seed always produce the same reports.

## Looking at a Game

These commands only read the game; each except `inspect` takes `--path` like the others.

```bash
# Every system and its planets; --planets=false lists only the systems,
# --wormholes adds a list of the natural wormholes
fh list galaxy [--planets=false] [--wormholes]

# The systems species N has visited, with LSNs, colonies and ships
fh list scanned --species N

# Species N's scan of the system at X Y Z, as a SCAN order shows it
fh scan N X Y Z

# Every species' colonies and ships within R parsecs of X Y Z, or with
# --systems, the star systems there, nearest first
fh scan-near --x X --y Y --z Z --range R [--systems]

# Game values, printed on one line: d_num_species, num_natural_wormholes,
# num_planets, num_species, num_stars, radius, turn_number
fh show num_stars num_planets radius

# A crude map of the galaxy, or (without --ascii) a printable map written
# to galaxy.map in the game's folder
fh show galaxy [--ascii]

# The record size of each binary .dat file
fh inspect
```

They print what the C engine prints, with these differences.
`scan` and `scan-near` stop with an error on a coordinate or range outside the galaxy, where the C engine printed the error and carried on (Far-Horizons#24).
`scan-near` lists every ship in range, where the C engine left out the odd-numbered ships that had a destination (Far-Horizons#22).
`scan-near --systems` lists each system's own planets, where the C engine showed them one orbit late (Far-Horizons#23).
`list galaxy` gives a system's planets an LSN column when the system itself has an ideal home planet or colony; the C engine missed one in orbit 1 and could take the next system's (Far-Horizons#25).

## Create Galaxy

The `fh create galaxy` command initializes a new game by populating the database tables for:

* `galaxy`, which contains the parameters for the galaxy
* `stars`, which contains data for all the systems in the galaxy
* `planets`, which contains data for all the planets in the galaxy

The command accepts the following options:

* --num-species=integer, required, defines the number of species
* --stars=integer, optional (defaults to a value based on the number of species)
* --less-crowded, optional (defaults to false, not allowed with --stars)
* --radius=integer, optional (defaults to a value based on the number of stars)
* --suggest-values, optional (defaults to false)
* --path=text, optional, the path to the game files (defaults to the current folder)

The number of species is used to determine the number of stars in the galaxy.
The number of stars is used to determine the radius.
As a game master, you can specify the values, or let the program determine them.
You can also use the `--suggest-values` flag to display suggested values based on the number of species.

The `--less-crowded` flag increases the number of stars by about 50%.
(It has no effect if you specify the number of stars yourself.)

Increasing the number of stars tends to slow the pace of the game since it will take longer for species to encounter each other.

### Notes
You can't create multiple galaxies in the same game database.
Any attempt to do so will fail immediately.

If you want to rebuild a galaxy, you must reinitialize the game database.

