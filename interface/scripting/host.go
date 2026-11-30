package scripting

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"

	"go.starlark.net/lib/json"
	"go.starlark.net/lib/math"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"
)

// Scope is the immutable access scope chosen at the command line; a script cannot
// change it, so an adversarial agent cannot widen its own view.
type Scope int

const (
	ScopeGM     Scope = iota // --gm: every species visible
	ScopePlayer              // --species <id>: only that species visible
)

// DefaultMaxSteps caps the Starlark execution steps a script may take. The count
// is deterministic, so a runaway script fails the same way on every engine.
const DefaultMaxSteps = 100_000_000

// fileOptions is the Starlark dialect scripts are written in. Plain Starlark
// rejects top-level if/for, while loops, recursion, and global reassignment —
// limits meant for build configuration that only get in the way of scripts. The
// step cap bounds the loops these options allow.
var fileOptions = &syntax.FileOptions{
	Set:             true,
	While:           true,
	TopLevelControl: true,
	GlobalReassign:  true,
	Recursion:       true,
}

// Host runs a sandboxed Starlark script against a Game under a fixed scope. The
// Game supplies the data; the Host supplies the sandbox and the access policy.
type Host struct {
	game      Game
	scope     Scope
	speciesID int // valid only when scope == ScopePlayer

	out      io.Writer // where print writes; the script's result
	maxSteps uint64
}

// NewHost returns a Host bound to a Game and the immutable scope. speciesID is
// meaningful only for ScopePlayer. Script output goes to standard output.
func NewHost(game Game, scope Scope, speciesID int) *Host {
	return &Host{game: game, scope: scope, speciesID: speciesID, out: os.Stdout, maxSteps: DefaultMaxSteps}
}

// SetOutput redirects the script's print output to w.
func (h *Host) SetOutput(w io.Writer) { h.out = w }

// Run executes the script file in a sandbox. Starlark has no ambient I/O, clock,
// or randomness, and load() is disabled (the thread has no loader), so a script
// reaches game data only through the scoped verbs in the predeclared fh module.
// The deterministic math and json modules are also predeclared.
func (h *Host) Run(scriptPath string) error {
	thread := &starlark.Thread{
		Name: "script",
		Print: func(_ *starlark.Thread, msg string) {
			fmt.Fprintln(h.out, msg)
		},
	}
	thread.SetMaxExecutionSteps(h.maxSteps)

	predeclared := starlark.StringDict{
		"fh": &starlarkstruct.Module{
			Name: "fh",
			Members: starlark.StringDict{
				"current_turn":  starlark.NewBuiltin("fh.current_turn", h.currentTurn),
				"turn_status":   starlark.NewBuiltin("fh.turn_status", h.turnStatus),
				"orders":        starlark.NewBuiltin("fh.orders", h.orders),
				"report":        starlark.NewBuiltin("fh.report", h.report),
				"species_stats": starlark.NewBuiltin("fh.species_stats", h.speciesStats),
			},
		},
		"math": math.Module,
		"json": json.Module,
	}

	_, err := starlark.ExecFileOptions(fileOptions, thread, scriptPath, nil, predeclared)
	var evalErr *starlark.EvalError
	if errors.As(err, &evalErr) {
		return errors.New(evalErr.Backtrace())
	}
	return err
}

// resolveSpecies maps the optional species argument to the species a per-species
// verb should act on, enforcing the scope. arg == 0 means the argument was
// omitted.
//
//   - Player scope: the species is fixed to the caller's id; an explicit id that
//     is not the caller's is denied.
//   - GM scope: a species id is required (there is no implied single species).
func (h *Host) resolveSpecies(arg int) (int, error) {
	if h.scope == ScopePlayer {
		if arg != 0 && arg != h.speciesID {
			return 0, fmt.Errorf("species %d is not visible in this scope", arg)
		}
		return h.speciesID, nil
	}
	if arg == 0 {
		return 0, fmt.Errorf("a species id is required under --gm")
	}
	return arg, nil
}

// visibleSpecies returns the species ids the caller may see, ascending: the
// whole roster under GM, just the caller's species under player scope.
func (h *Host) visibleSpecies() ([]int, error) {
	if h.scope == ScopePlayer {
		return []int{h.speciesID}, nil
	}
	ids, err := h.game.SpeciesIDs()
	if err != nil {
		return nil, err
	}
	out := append([]int(nil), ids...)
	sort.Ints(out)
	return out, nil
}

// currentTurn implements fh.current_turn() -> int.
func (h *Host) currentTurn(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if err := starlark.UnpackArgs(b.Name(), args, kwargs); err != nil {
		return nil, err
	}
	n, err := h.game.CurrentTurn()
	if err != nil {
		return nil, err
	}
	return starlark.MakeInt(n), nil
}

// turnStatus implements fh.turn_status(turn) -> "pending" | "resolved".
func (h *Host) turnStatus(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var turn int
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "turn", &turn); err != nil {
		return nil, err
	}
	status, err := h.game.TurnStatus(turn)
	if err != nil {
		return nil, err
	}
	return starlark.String(status), nil
}

// unpackTurnSpecies unpacks the (turn, species?) arguments shared by the
// per-species verbs. An omitted species is returned as 0.
func unpackTurnSpecies(b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (turn, species int, err error) {
	err = starlark.UnpackArgs(b.Name(), args, kwargs, "turn", &turn, "species?", &species)
	return turn, species, err
}

// orders implements fh.orders(turn, species=None) -> str | None. It returns the
// entire orders file, or None when no orders were submitted.
func (h *Host) orders(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	turn, arg, err := unpackTurnSpecies(b, args, kwargs)
	if err != nil {
		return nil, err
	}
	species, err := h.resolveSpecies(arg)
	if err != nil {
		return nil, err
	}
	content, ok, err := h.game.Orders(turn, species)
	if err != nil {
		return nil, err
	}
	if !ok {
		return starlark.None, nil
	}
	return starlark.String(content), nil
}

// report implements fh.report(turn, species=None) -> str. It fails if the turn
// has not been resolved.
func (h *Host) report(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	turn, arg, err := unpackTurnSpecies(b, args, kwargs)
	if err != nil {
		return nil, err
	}
	species, err := h.resolveSpecies(arg)
	if err != nil {
		return nil, err
	}
	content, err := h.game.Report(turn, species)
	if err != nil {
		return nil, err
	}
	return starlark.String(content), nil
}

// speciesStats implements fh.species_stats(turn, species=None). With a species
// (always, under player scope) it returns one stats struct; under GM scope with
// the species omitted it returns a list of every species' stats, ascending.
func (h *Host) speciesStats(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	turn, arg, err := unpackTurnSpecies(b, args, kwargs)
	if err != nil {
		return nil, err
	}

	if h.scope == ScopeGM && arg == 0 {
		ids, err := h.visibleSpecies()
		if err != nil {
			return nil, err
		}
		all := make([]starlark.Value, 0, len(ids))
		for _, id := range ids {
			stats, err := h.game.SpeciesStats(turn, id)
			if err != nil {
				return nil, err
			}
			all = append(all, statsToStruct(stats))
		}
		return starlark.NewList(all), nil
	}

	species, err := h.resolveSpecies(arg)
	if err != nil {
		return nil, err
	}
	stats, err := h.game.SpeciesStats(turn, species)
	if err != nil {
		return nil, err
	}
	return statsToStruct(stats), nil
}

// statsToStruct converts a SpeciesStats into the immutable struct the script
// sees. tech is a nested struct, so s.tech.MI reads a tech level.
func statsToStruct(s SpeciesStats) *starlarkstruct.Struct {
	tech := make(starlark.StringDict, len(s.Tech))
	for name, level := range s.Tech {
		tech[name] = starlark.MakeInt(level)
	}
	return starlarkstruct.FromStringDict(starlarkstruct.Default, starlark.StringDict{
		"species":          starlark.MakeInt(s.Species),
		"name":             starlark.String(s.Name),
		"tech":             starlarkstruct.FromStringDict(starlarkstruct.Default, tech),
		"total_production": starlark.MakeInt(s.TotalProduction),
		"num_planets":      starlark.MakeInt(s.NumPlanets),
		"num_ships":        starlark.MakeInt(s.NumShips),
		"num_shipyards":    starlark.MakeInt(s.NumShipyards),
		"offensive_power":  starlark.MakeInt(s.OffensivePower),
		"defensive_power":  starlark.MakeInt(s.DefensivePower),
		"econ_units":       starlark.MakeInt(s.EconUnits),
	})
}
