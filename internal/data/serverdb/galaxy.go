package serverdb

import (
	"context"
	"fmt"
	"strconv"

	"github.com/playbymail/fh/internal/cerrs"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// galaxyConfigMigration is migration 5: a game's configured galaxy parameters
// before the galaxy is generated (#106).
const galaxyConfigMigration = `
-- A game's configured galaxy parameters before the galaxy is generated (#106).
-- One row per game, written when the gamemaster saves the configuration. A
-- game without a row has no saved parameters yet and uses engine.SuggestGalaxy
-- defaults. The game's master seed is game.seed (migration 3).
CREATE TABLE game_galaxy_config (
  game_id      INTEGER PRIMARY KEY,
  species      INTEGER NOT NULL,
  stars        INTEGER NOT NULL,
  radius       INTEGER NOT NULL,
  less_crowded INTEGER NOT NULL,
  FOREIGN KEY (game_id) REFERENCES game(id) ON DELETE CASCADE
) WITHOUT ROWID;
`

// GalaxyConfig holds a game's configured galaxy parameters before generation
// (#106): species capacity, star count, radius, the less-crowded flag, and
// the game's master seed (kept in game.seed).
type GalaxyConfig struct {
	Species     int
	Stars       int
	Radius      int
	LessCrowded bool
	Seed        uint64
}

// GalaxyConfig returns the game's saved galaxy parameters and master seed,
// reporting in saved whether parameters have been saved for the game yet.
// Even when saved is false, cfg.Seed holds the game's master seed. No such
// game gives cerrs.ErrNotExist.
func (s *DB) GalaxyConfig(ctx context.Context, gameID int64) (cfg GalaxyConfig, saved bool, err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return GalaxyConfig{}, false, err
	}
	defer s.pool.Put(conn)

	found := false
	err = sqlitex.Execute(conn, `
		SELECT g.seed, c.species, c.stars, c.radius, c.less_crowded
		FROM game g
		LEFT JOIN game_galaxy_config c ON c.game_id = g.id
		WHERE g.id = ?
	`, &sqlitex.ExecOptions{
		Args: []any{gameID},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			found = true
			seed, perr := strconv.ParseUint(stmt.ColumnText(0), 10, 64)
			if perr != nil {
				return fmt.Errorf("game %d seed %q: %w", gameID, stmt.ColumnText(0), perr)
			}
			cfg.Seed = seed
			if !stmt.ColumnIsNull(1) {
				saved = true
				cfg.Species = stmt.ColumnInt(1)
				cfg.Stars = stmt.ColumnInt(2)
				cfg.Radius = stmt.ColumnInt(3)
				cfg.LessCrowded = stmt.ColumnBool(4)
			}
			return nil
		},
	})
	if err != nil {
		return GalaxyConfig{}, false, err
	}
	if !found {
		return GalaxyConfig{}, false, fmt.Errorf("game %d: %w", gameID, cerrs.ErrNotExist)
	}
	return cfg, saved, nil
}

// SetGalaxyConfig saves the game's galaxy parameters and master seed,
// recording an audit event when anything changes. Calling it with the values
// already saved changes and records nothing. No such game gives
// cerrs.ErrNotExist.
func (s *DB) SetGalaxyConfig(ctx context.Context, by, gameID int64, cfg GalaxyConfig) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return err
	}
	defer endFn(&err)

	var old GalaxyConfig
	found, saved := false, false
	err = sqlitex.Execute(conn, `
		SELECT g.seed, c.species, c.stars, c.radius, c.less_crowded
		FROM game g
		LEFT JOIN game_galaxy_config c ON c.game_id = g.id
		WHERE g.id = ?
	`, &sqlitex.ExecOptions{
		Args: []any{gameID},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			found = true
			seed, perr := strconv.ParseUint(stmt.ColumnText(0), 10, 64)
			if perr != nil {
				return fmt.Errorf("game %d seed %q: %w", gameID, stmt.ColumnText(0), perr)
			}
			old.Seed = seed
			if !stmt.ColumnIsNull(1) {
				saved = true
				old.Species = stmt.ColumnInt(1)
				old.Stars = stmt.ColumnInt(2)
				old.Radius = stmt.ColumnInt(3)
				old.LessCrowded = stmt.ColumnBool(4)
			}
			return nil
		},
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("game %d: %w", gameID, cerrs.ErrNotExist)
	}
	if saved && old == cfg {
		return nil
	}

	lessCrowded := 0
	if cfg.LessCrowded {
		lessCrowded = 1
	}
	err = sqlitex.Execute(conn, `
		INSERT INTO game_galaxy_config (game_id, species, stars, radius, less_crowded)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (game_id) DO UPDATE SET
			species      = excluded.species,
			stars        = excluded.stars,
			radius       = excluded.radius,
			less_crowded = excluded.less_crowded
	`, &sqlitex.ExecOptions{Args: []any{gameID, cfg.Species, cfg.Stars, cfg.Radius, lessCrowded}})
	if err != nil {
		return err
	}
	if old.Seed != cfg.Seed {
		err = sqlitex.Execute(conn, `UPDATE game SET seed = ? WHERE id = ?`,
			&sqlitex.ExecOptions{Args: []any{strconv.FormatUint(cfg.Seed, 10), gameID}})
		if err != nil {
			return err
		}
	}

	detail := fmt.Sprintf("%d species, %d stars, radius %d, seed %d", cfg.Species, cfg.Stars, cfg.Radius, cfg.Seed)
	if cfg.LessCrowded {
		detail += ", less crowded"
	}
	return recordAudit(conn, AuditEvent{
		Action:  AuditGameGalaxyConfig,
		ActorID: by,
		GameID:  gameID,
		Detail:  detail,
	})
}
