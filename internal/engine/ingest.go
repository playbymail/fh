package engine

// Ingest builds an in-memory model.World from a JSON state directory
// (galaxy.json, systems.json, species.NNN.json, the per-species event logs
// spNN.log and the locations index locations.dat), the layout the JSON store
// writes. The parsing lives in internal/data/fhjson, shared with that store.

import (
	"github.com/playbymail/fh/internal/data/fhjson"
	"github.com/playbymail/fh/internal/model"
)

// LoadWorldFromDir reads a JSON state directory into a model.World.
func LoadWorldFromDir(dir string) (*model.World, error) {
	return fhjson.ReadWorld(dir)
}
