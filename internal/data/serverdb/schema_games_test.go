package serverdb

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// The tests here check the games migration (schema_games.go) as SQL, through
// a connection: the methods that will use the tables come with their issues.

// people are the accounts a test game is made with.
type people struct {
	gm, player, other int64
}

// gamesDB opens a private in-memory database with three accounts and returns
// a connection to it.
func gamesDB(t *testing.T) (*sqlite.Conn, people) {
	t.Helper()
	_, conn, p := gamesStore(t)
	return conn, p
}

// gamesStore opens a private in-memory database with three accounts and
// returns it with a connection for the test's own statements.
func gamesStore(t *testing.T) (*DB, *sqlite.Conn, people) {
	t.Helper()
	ctx := context.Background()
	st, err := OpenMemory("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	var p people
	for _, a := range []struct {
		id   *int64
		name string
	}{{&p.gm, "gm"}, {&p.player, "player"}, {&p.other, "other"}} {
		if *a.id, err = st.CreateAccount(ctx, NoAccount, Account{Username: a.name}, "pw"); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := st.pool.Take(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.pool.Put(conn) })
	return st, conn, p
}

// run executes one statement, which must succeed.
func run(t *testing.T, conn *sqlite.Conn, query string, args ...any) {
	t.Helper()
	if err := sqlitex.Execute(conn, query, &sqlitex.ExecOptions{Args: args}); err != nil {
		t.Fatalf("%s %v: %v", query, args, err)
	}
}

// refused executes one statement, which a constraint must refuse.
func refused(t *testing.T, conn *sqlite.Conn, what, query string, args ...any) {
	t.Helper()
	err := sqlitex.Execute(conn, query, &sqlitex.ExecOptions{Args: args})
	if err == nil {
		t.Errorf("%s: accepted, want a constraint error", what)
	} else if sqlite.ErrCode(err).ToPrimary() != sqlite.ResultConstraint {
		t.Errorf("%s: %v, want a constraint error", what, err)
	}
}

// rows returns each result row of a query as one string, in order.
func rows(t *testing.T, conn *sqlite.Conn, query string, args ...any) []string {
	t.Helper()
	var out []string
	err := sqlitex.Execute(conn, query, &sqlitex.ExecOptions{
		Args: args,
		ResultFunc: func(stmt *sqlite.Stmt) error {
			cols := make([]string, stmt.ColumnCount())
			for i := range cols {
				if stmt.ColumnType(i) == sqlite.TypeNull {
					cols[i] = "NULL"
				} else {
					cols[i] = stmt.ColumnText(i)
				}
			}
			out = append(out, strings.Join(cols, "|"))
			return nil
		},
	})
	if err != nil {
		t.Fatalf("%s %v: %v", query, args, err)
	}
	return out
}

// column is one column of a table, from PRAGMA table_info.
type column struct {
	name, typ string
	notNull   bool
	pk        int // position in the primary key, from 1; 0 if not in it
}

// columns returns the columns of a table.
func columns(t *testing.T, conn *sqlite.Conn, table string) []column {
	t.Helper()
	var cols []column
	err := sqlitex.Execute(conn, "SELECT name, type, \"notnull\", pk FROM pragma_table_info(?)", &sqlitex.ExecOptions{
		Args: []any{table},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			cols = append(cols, column{stmt.ColumnText(0), stmt.ColumnText(1), stmt.ColumnBool(2), stmt.ColumnInt(3)})
			return nil
		},
	})
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns of %s: %v", table, err)
	}
	return cols
}

// row is the values of a row to insert, by column.
type row map[string]any

// with returns a copy of r with the values of more added.
func (r row) with(more row) row {
	out := row{}
	for _, m := range []row{r, more} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// tryInsert adds a row and returns its row ID. A NOT NULL column that is not
// given gets the zero value of its type, so a test names only the columns it
// is about. A value for a column the table does not have is left out, so one
// row can be offered to several tables.
func tryInsert(t *testing.T, conn *sqlite.Conn, table string, values row) (int64, error) {
	t.Helper()
	var names, marks []string
	var args []any
	for _, c := range columns(t, conn, table) {
		v, given := values[c.name]
		switch {
		case given:
		case !c.notNull || c.name == "id":
			continue // NULL, or an ID for SQLite to choose
		case c.typ == "INTEGER":
			v = 0
		case c.typ == "TEXT":
			v = ""
		case c.typ == "BLOB":
			v = []byte{}
		default:
			t.Fatalf("%s.%s: no zero value for type %q", table, c.name, c.typ)
		}
		names = append(names, c.name)
		marks = append(marks, "?")
		args = append(args, v)
	}
	query := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(names, ", "), strings.Join(marks, ", "))
	err := sqlitex.Execute(conn, query, &sqlitex.ExecOptions{Args: args})
	return conn.LastInsertRowID(), err
}

// insert adds a row, which must succeed, and returns its row ID.
func insert(t *testing.T, conn *sqlite.Conn, table string, values row) int64 {
	t.Helper()
	id, err := tryInsert(t, conn, table, values)
	if err != nil {
		t.Fatalf("insert into %s %v: %v", table, values, err)
	}
	return id
}

// refusedInsert adds a row, which a constraint must refuse.
func refusedInsert(t *testing.T, conn *sqlite.Conn, what, table string, values row) {
	t.Helper()
	_, err := tryInsert(t, conn, table, values)
	if err == nil {
		t.Errorf("%s: %s accepted it, want a constraint error", what, table)
	} else if sqlite.ErrCode(err).ToPrimary() != sqlite.ResultConstraint {
		t.Errorf("%s: %s: %v, want a constraint error", what, table, err)
	}
}

// allTables returns every table of the database.
func allTables(t *testing.T, conn *sqlite.Conn) []string {
	t.Helper()
	return rows(t, conn, `SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
}

// gameTables returns the tables the games migration makes.
func gameTables(t *testing.T, conn *sqlite.Conn) []string {
	t.Helper()
	return slices.DeleteFunc(allTables(t, conn), func(name string) bool {
		return name == "account" || name == "session" || name == "audit_event" || name == "job"
	})
}

// hasColumn reports whether a table has a column.
func hasColumn(t *testing.T, conn *sqlite.Conn, table, name string) bool {
	t.Helper()
	return slices.ContainsFunc(columns(t, conn, table), func(c column) bool { return c.name == name })
}

// key returns the primary key columns of a table, in order.
func key(t *testing.T, conn *sqlite.Conn, table string) []string {
	t.Helper()
	var pk []column
	for _, c := range columns(t, conn, table) {
		if c.pk > 0 {
			pk = append(pk, c)
		}
	}
	slices.SortFunc(pk, func(a, b column) int { return a.pk - b.pk })
	var names []string
	for _, c := range pk {
		names = append(names, c.name)
	}
	return names
}

// turnTables returns the world tables whose rows belong to a turn: all but
// the fixed ones.
func turnTables(t *testing.T, conn *sqlite.Conn) []string {
	t.Helper()
	var out []string
	for _, table := range gameTables(t, conn) {
		if strings.HasPrefix(table, "world_") && hasColumn(t, conn, table, "turn_no") {
			out = append(out, table)
		}
	}
	return out
}

// datedTables returns the world tables that are read as of a turn: those
// whose key ends with turn_no.
func datedTables(t *testing.T, conn *sqlite.Conn) []string {
	t.Helper()
	var out []string
	for _, table := range turnTables(t, conn) {
		if k := key(t, conn, table); k[len(k)-1] == "turn_no" {
			out = append(out, table)
		}
	}
	return out
}

// asOf returns cols of the rows of a dated table in effect at a turn of a
// game, in key order: for each key, the row with the greatest turn_no that is
// not after the turn. It is the query the schema is built to answer.
func asOf(t *testing.T, conn *sqlite.Conn, table, cols string, game int64, turn int) []string {
	t.Helper()
	k := key(t, conn, table)
	if k[len(k)-1] != "turn_no" {
		t.Fatalf("%s is not a dated table: its key is %v", table, k)
	}
	var same, order []string
	for _, name := range k[:len(k)-1] {
		same = append(same, fmt.Sprintf("%s = a.%[1]s", name))
		order = append(order, "a."+name)
	}
	return rows(t, conn, fmt.Sprintf(`SELECT %s FROM %s a WHERE a.game_id = ?1 AND a.turn_no =
		(SELECT MAX(turn_no) FROM %[2]s WHERE %s AND turn_no <= ?2) ORDER BY %s`,
		cols, table, strings.Join(same, " AND "), strings.Join(order, ", ")), game, turn)
}

// seededGame is a game seedGame made.
type seededGame struct {
	id                 int64
	species1, species2 int64 // the species p.player and p.other play from turn 0
}

// seedTurn stores a row for a turn in every world table that has turns. The
// values that matter to a test say which turn they are of. Species 1 has
// visited system 1 2 3, has met species 2 and calls it an ally; species 2
// calls species 1 an enemy.
func seedTurn(t *testing.T, conn *sqlite.Conn, g seededGame, turn int) {
	t.Helper()
	at := row{"game_id": g.id, "turn_no": turn}
	planet := at.with(row{"x": 1, "y": 2, "z": 3, "orbit": 1})
	insert(t, conn, "world_galaxy", at.with(row{"turn_number": turn, "num_species": 2}))
	insert(t, conn, "world_planet", planet.with(row{"mining_difficulty": 100 + turn}))
	insert(t, conn, "world_planet_gas", planet.with(row{"slot": 2, "gas": 7, "percent": 20 + turn}))
	for no, id := range []int64{g.species1, g.species2} {
		sp := at.with(row{"species_id": id})
		insert(t, conn, "world_species", sp.with(row{"name": fmt.Sprintf("Species %d", no+1), "econ_units": 10 * turn}))
		insert(t, conn, "world_species_neutral_gas", sp.with(row{"slot": 0, "gas": 4}))
		insert(t, conn, "world_species_poison_gas", sp.with(row{"slot": 0, "gas": 9}))
		insert(t, conn, "world_species_tech", sp.with(row{"tech": 2, "level": 10 + turn}))
		insert(t, conn, "world_nampla", sp.with(row{"idx": 0, "pop_units": turn}))
		insert(t, conn, "world_nampla_item", sp.with(row{"idx": 0, "item": 5, "quantity": 30 + turn}))
		insert(t, conn, "world_ship", sp.with(row{"idx": 0, "name": "Scout", "x": turn}))
		insert(t, conn, "world_ship_item", sp.with(row{"idx": 0, "item": 4, "quantity": 2 + turn}))
		insert(t, conn, "world_species_log", sp.with(row{"body": []byte(fmt.Sprintf("log %d of turn %d", no+1, turn))}))
		insert(t, conn, "world_report", sp.with(row{"body": []byte(fmt.Sprintf("report %d of turn %d", no+1, turn))}))
	}
	holds := at.with(row{"is_active": 1})
	insert(t, conn, "world_system_visit", holds.with(row{"species_id": g.species1, "x": 1, "y": 2, "z": 3}))
	insert(t, conn, "world_species_contact", holds.with(row{"species_id": g.species1, "contact_id": g.species2}))
	insert(t, conn, "world_species_ally", holds.with(row{"species_id": g.species1, "ally_id": g.species2}))
	insert(t, conn, "world_species_enemy", holds.with(row{"species_id": g.species2, "enemy_id": g.species1}))
	insert(t, conn, "world_location", at.with(row{"seq": 0, "species_id": g.species1, "x": 1, "y": 2, "z": 3}))
	insert(t, conn, "world_transaction", at.with(row{"seq": 0}))
	insert(t, conn, "world_message", at.with(row{"number": turn + 1, "text": "hello"}))
}

// seedGame stores a game with a row in every table of the games migration:
// two species, the fixed parts of the world, turn 0 released, turn 1 open
// with orders from species 1, and one completed run of turn 1 whose
// candidate, the world rows of turn 1, waits for review.
func seedGame(t *testing.T, conn *sqlite.Conn, p people) seededGame {
	t.Helper()
	g := seededGame{id: insert(t, conn, "game", row{"state": "active", "is_active": 1, "created_by": p.gm})}
	game := row{"game_id": g.id}
	insert(t, conn, "game_manager", game.with(row{"account_id": p.gm, "is_active": 1}))
	insert(t, conn, "game_galaxy_config", game.with(row{"species": 15, "stars": 90, "radius": 20, "less_crowded": 0}))
	g.species1 = insert(t, conn, "species", game.with(row{"species_no": 1}))
	g.species2 = insert(t, conn, "species", game.with(row{"species_no": 2}))
	insert(t, conn, "species_request", row{"species_id": g.species1})

	insert(t, conn, "world_system", game.with(row{"x": 1, "y": 2, "z": 3}))
	insert(t, conn, "world_template_planet", game.with(row{"num_planets": 3, "orbit": 1}))
	insert(t, conn, "world_template_planet_gas", game.with(row{"num_planets": 3, "orbit": 1, "slot": 0, "gas": 7, "percent": 20}))

	insert(t, conn, "turn", game.with(row{"turn_no": 0, "released_by": p.gm, "released_at": "2026-12-01T00:00:00Z"}))
	plays := game.with(row{"turn_no": 0, "state": "active", "is_active": 1})
	insert(t, conn, "species_player", plays.with(row{"species_id": g.species1, "account_id": p.player}))
	insert(t, conn, "species_player", plays.with(row{"species_id": g.species2, "account_id": p.other}))
	seedTurn(t, conn, g, 0)
	insert(t, conn, "turn", game.with(row{"turn_no": 1}))
	seedTurn(t, conn, g, 1)

	orders := game.with(row{"turn_no": 1, "species_id": g.species1})
	insert(t, conn, "orders_draft", orders)
	insert(t, conn, "orders_revision", orders.with(row{"revision_no": 1, "submitted_by": p.player}))

	turnRun := game.with(row{"turn_no": 1, "run_no": 1})
	insert(t, conn, "turn_run", turnRun.with(row{"is_active": 1, "started_by": p.gm, "ended_at": "2026-12-02T00:00:00Z"}))
	insert(t, conn, "turn_run_orders", turnRun.with(row{"species_id": g.species1, "revision_no": 1}))
	insert(t, conn, "turn_run_orders", turnRun.with(row{"species_id": g.species2, "default_body": []byte("START COMBAT\nEND\n")}))
	insert(t, conn, "turn_run_step", turnRun.with(row{"seq": 1, "name": "locations", "ended_at": "2026-12-02T00:00:00Z"}))
	return g
}

// release releases a game's open turn.
func release(t *testing.T, conn *sqlite.Conn, g seededGame, by int64) {
	t.Helper()
	run(t, conn, `UPDATE turn SET released_by = ?, released_at = '2026-12-04T00:00:00Z' WHERE game_id = ? AND released_at IS NULL`, by, g.id)
}

// gameRows returns every row of a table that belongs to a game, sorted.
func gameRows(t *testing.T, conn *sqlite.Conn, table string, game int64) []string {
	t.Helper()
	where := "game_id = ?"
	switch {
	case table == "game":
		where = "id = ?"
	case !hasColumn(t, conn, table, "game_id"):
		where = "species_id IN (SELECT id FROM species WHERE game_id = ?)"
	}
	out := rows(t, conn, "SELECT * FROM "+table+" WHERE "+where, game)
	slices.Sort(out)
	return out
}

// TestMigrationsKeepAccounts checks a database made with only the first
// migration is brought up to date on open with its accounts and sessions as
// they were, and with foreign keys still enforced.
func TestMigrationsKeepAccounts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := sqlite.OpenConn(filepath.Join(dir, DatabaseName), sqlite.OpenReadWrite|sqlite.OpenCreate|sqlite.OpenWAL)
	if err != nil {
		t.Fatal(err)
	}
	err = sqlitex.ExecuteScript(conn, schema.Migrations[0]+fmt.Sprintf(`
		PRAGMA application_id = %d;
		PRAGMA user_version = 1;
		INSERT INTO account (id, username, display_name, email, password_hash, administrator, gamemaster, disabled, created_at)
		VALUES (3, 'orion', 'Orion', 'o@example.com', 'hash', 1, 0, 0, '2026-12-01T00:00:00Z'),
		       (7, 'vega', 'Vega', '', 'hash', 0, 1, 1, '2026-12-01T00:00:00Z');
		INSERT INTO session (token_hash, account_id, user_agent, created_at, last_seen_at, expires_at)
		VALUES (x'01', 3, 'ua', 'c', 's', 'e'), (x'02', 7, 'ua', 'c', 's', 'e');`, ApplicationID), nil)
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v, _ := st.SchemaVersion(ctx); v != fmt.Sprint(len(schema.Migrations)) {
		t.Errorf("schema version %s after open, want %d", v, len(schema.Migrations))
	}
	conn, err = st.pool.Take(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer st.pool.Put(conn)

	want := []string{
		"3|orion|Orion|o@example.com|hash|1|0|0|2026-12-01T00:00:00Z",
		"7|vega|Vega||hash|0|1|1|2026-12-01T00:00:00Z",
	}
	if got := rows(t, conn, `SELECT * FROM account ORDER BY id`); !slices.Equal(got, want) {
		t.Errorf("accounts after the migrations:\n got %v\nwant %v", got, want)
	}
	if got, want := rows(t, conn, `SELECT hex(token_hash), account_id FROM session ORDER BY 1`), []string{"01|3", "02|7"}; !slices.Equal(got, want) {
		t.Errorf("sessions after the migrations: %v, want %v", got, want)
	}
	refused(t, conn, "a second account named orion in another case",
		`INSERT INTO account (username, display_name, email, password_hash, administrator, gamemaster, disabled, created_at)
		VALUES ('ORION', '', '', '', 0, 0, 0, '')`)

	// The rebuilt account table is the one session refers to.
	if broken := rows(t, conn, `PRAGMA foreign_key_check`); len(broken) != 0 {
		t.Errorf("foreign key check: %v", broken)
	}
	refused(t, conn, "a session of no account",
		`INSERT INTO session (token_hash, account_id, user_agent, created_at, last_seen_at, expires_at) VALUES (x'03', 99, '', '', '', '')`)
	run(t, conn, `DELETE FROM account WHERE id = 7`)
	if got, want := rows(t, conn, `SELECT hex(token_hash) FROM session`), []string{"01"}; !slices.Equal(got, want) {
		t.Errorf("sessions after removing an account: %v, want %v", got, want)
	}

	// The migrated database takes a game, and gives out no old account ID.
	var p people
	for _, a := range []struct {
		id   *int64
		name string
	}{{&p.gm, "gm"}, {&p.player, "player"}, {&p.other, "other"}} {
		if *a.id, err = st.CreateAccount(ctx, NoAccount, Account{Username: a.name}, "pw"); err != nil {
			t.Fatal(err)
		}
	}
	if p.gm != 8 {
		t.Errorf("the first new account has ID %d, want 8: 7 was removed and is not used again", p.gm)
	}
	seedGame(t, conn, p)
}

// TestSchemaForeignKeys checks every foreign key of the schema names a
// primary key or a unique key of its parent. SQLite does not check that when
// a table is created; a key that does not is an error only when a statement
// first needs it.
func TestSchemaForeignKeys(t *testing.T) {
	t.Parallel()
	conn, _ := gamesDB(t)
	checked := 0
	for _, table := range allTables(t, conn) {
		keys := map[string][]string{} // foreign key ID and parent -> parent columns
		for _, r := range rows(t, conn, `SELECT id || ' -> ' || "table", "to" FROM pragma_foreign_key_list(?) ORDER BY id, seq`, table) {
			key, to, _ := strings.Cut(r, "|")
			keys[key] = append(keys[key], to)
		}
		for key, to := range keys {
			_, parent, _ := strings.Cut(key, " -> ")
			var pk []column
			for _, c := range columns(t, conn, parent) {
				if c.pk > 0 {
					pk = append(pk, c)
				}
			}
			var pkNames []string
			for _, c := range pk {
				pkNames = append(pkNames, c.name)
			}
			unique := [][]string{pkNames}
			for _, index := range rows(t, conn, `SELECT name FROM pragma_index_list(?) WHERE "unique" AND NOT partial`, parent) {
				unique = append(unique, rows(t, conn, `SELECT name FROM pragma_index_info(?) ORDER BY seqno`, index))
			}
			slices.Sort(to)
			if !slices.ContainsFunc(unique, func(u []string) bool { slices.Sort(u); return slices.Equal(u, to) }) {
				t.Errorf("%s: foreign key to %s(%s) is not a key of %s", table, parent, strings.Join(to, ", "), parent)
			}
			checked++
		}
	}
	if checked < 40 {
		t.Errorf("checked %d foreign keys; the schema has more", checked)
	}
}

// TestIDsAreNeverReused checks no table gives an ID to a second row: SQLite
// otherwise gives the ID of a removed newest row to the next one, and an old
// link or reference would then reach something else.
func TestIDsAreNeverReused(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)

	// Every table whose key SQLite chooses must say so.
	generated := 0
	for _, table := range allTables(t, conn) {
		var pk []column
		for _, c := range columns(t, conn, table) {
			if c.pk > 0 {
				pk = append(pk, c)
			}
		}
		sql := rows(t, conn, `SELECT sql FROM sqlite_schema WHERE name = ?`, table)[0]
		if len(pk) != 1 || pk[0].typ != "INTEGER" || strings.Contains(sql, "WITHOUT ROWID") {
			continue
		}
		generated++
		if !strings.Contains(sql, "AUTOINCREMENT") {
			t.Errorf("%s.%s is not AUTOINCREMENT", table, pk[0].name)
		}
	}
	if generated != 5 {
		t.Errorf("%d tables have generated IDs, want 5: account, game, species, audit_event and job", generated)
	}

	// Remove the newest row of each, then add one.
	game := insert(t, conn, "game", row{"created_by": p.gm})
	accounts := 0
	next := map[string]func() int64{
		"account": func() int64 {
			accounts++
			return insert(t, conn, "account", row{"username": fmt.Sprint("new", accounts)})
		},
		"game":        func() int64 { return insert(t, conn, "game", row{"created_by": p.gm}) },
		"species":     func() int64 { return insert(t, conn, "species", row{"game_id": game}) },
		"audit_event": func() int64 { return insert(t, conn, "audit_event", row{"action": "test"}) },
		"job": func() int64 {
			return insert(t, conn, "job", row{"game_id": game, "kind": "generate-galaxy", "status": "completed"})
		},
	}
	for table, add := range next {
		newest := add()
		run(t, conn, "DELETE FROM "+table+" WHERE id = ?", newest)
		if got := add(); got <= newest {
			t.Errorf("%s: ID %d was given out after row %d was removed", table, got, newest)
		}
	}
}

// TestGameRowsAreItsOwn checks two games in one database do not share a row:
// removing one removes its rows from every table and leaves the other's
// exactly as they were.
func TestGameRowsAreItsOwn(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	first, second := seedGame(t, conn, p), seedGame(t, conn, p)

	tables := gameTables(t, conn)
	before := map[string][]string{}
	for _, table := range tables {
		before[table] = gameRows(t, conn, table, second.id)
		if len(gameRows(t, conn, table, first.id)) == 0 || len(before[table]) == 0 {
			t.Fatalf("seedGame left %s empty: it must fill every table for this test to cover it", table)
		}
	}

	run(t, conn, `DELETE FROM game WHERE id = ?`, first.id)
	for _, table := range tables {
		left := rows(t, conn, "SELECT * FROM "+table)
		slices.Sort(left)
		if !slices.Equal(left, before[table]) {
			t.Errorf("%s after removing the first game:\n got %v\nwant %v", table, left, before[table])
		}
	}
	if got := rows(t, conn, `SELECT username FROM account ORDER BY id`); !slices.Equal(got, []string{"gm", "player", "other"}) {
		t.Errorf("accounts after removing a game: %v", got)
	}
	if broken := rows(t, conn, `PRAGMA foreign_key_check`); len(broken) != 0 {
		t.Errorf("foreign key check: %v", broken)
	}
}

// TestGamesKeepApart checks nothing in one game can name a species, a system
// or a turn of another, or one that does not exist.
func TestGamesKeepApart(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	a, b := seedGame(t, conn, p), seedGame(t, conn, p)
	insert(t, conn, "world_system", row{"game_id": b.id, "x": 7, "y": 8, "z": 9}) // a system only game b has

	// valid is a row of game a's open turn that every world table accepts
	// once the turn's own rows are out of the way.
	for _, table := range turnTables(t, conn) {
		run(t, conn, "DELETE FROM "+table+" WHERE game_id = ? AND turn_no = 1", a.id)
	}
	valid := row{"game_id": a.id, "turn_no": 1, "x": 1, "y": 2, "z": 3, "orbit": 1, "slot": 5, "tech": 5, "idx": 5, "item": 9, "seq": 5, "number": 50,
		"species_id": a.species2, "contact_id": a.species2, "ally_id": a.species1, "enemy_id": a.species2}
	checked := 0
	for _, table := range turnTables(t, conn) {
		refusedInsert(t, conn, "a row of a turn the game does not have", table, valid.with(row{"turn_no": 7}))
		checked++
		if hasColumn(t, conn, table, "species_id") {
			refusedInsert(t, conn, "a row of another game's species", table, valid.with(row{"species_id": b.species1}))
			refusedInsert(t, conn, "a row of a species that does not exist", table, valid.with(row{"species_id": 9999}))
			checked++
		}
		for _, other := range []string{"contact_id", "ally_id", "enemy_id"} {
			if hasColumn(t, conn, table, other) {
				refusedInsert(t, conn, "a relation with another game's species", table, valid.with(row{other: b.species2}))
				checked++
			}
		}
		insert(t, conn, table, valid) // the row itself is good: each refusal above was for the one value changed
	}
	for _, table := range []string{"world_planet", "world_planet_gas", "world_system_visit"} {
		refusedInsert(t, conn, "a row of a system only another game has", table, valid.with(row{"x": 7, "y": 8, "z": 9}))
		checked++
	}
	if checked < 40 {
		t.Errorf("checked %d references of the world tables; the schema has more", checked)
	}

	player := row{"game_id": a.id, "turn_no": 1, "species_id": a.species1, "account_id": p.gm, "is_active": 1}
	refusedInsert(t, conn, "a player of another game's species", "species_player", player.with(row{"species_id": b.species1}))
	refusedInsert(t, conn, "a player from a turn the game does not have", "species_player", player.with(row{"turn_no": 7}))
	refusedInsert(t, conn, "a player that is no account", "species_player", player.with(row{"account_id": 9999}))
	insert(t, conn, "species_player", player)

	orders := row{"game_id": a.id, "turn_no": 1, "species_id": b.species2, "revision_no": 1, "submitted_by": p.other}
	refusedInsert(t, conn, "a draft from another game's species", "orders_draft", orders)
	refusedInsert(t, conn, "a revision from another game's species", "orders_revision", orders)
	refused(t, conn, "run orders for another game's species",
		`UPDATE turn_run_orders SET species_id = ? WHERE game_id = ? AND species_id = ?`, b.species2, a.id, a.species2)
}

// TestReplaceGalaxy checks the stars of a game can be made again during
// setup: removing them removes what is in them, in that game only.
func TestReplaceGalaxy(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	g, other := seedGame(t, conn, p), seedGame(t, conn, p)
	inSystems := []string{"world_system", "world_planet", "world_planet_gas", "world_system_visit"}
	before := map[string][]string{}
	for _, table := range gameTables(t, conn) {
		before[table] = gameRows(t, conn, table, g.id)
	}

	run(t, conn, `DELETE FROM world_system WHERE game_id = ?`, g.id)
	for _, table := range gameTables(t, conn) {
		got := gameRows(t, conn, table, g.id)
		if slices.Contains(inSystems, table) {
			if len(got) != 0 {
				t.Errorf("%s after removing the stars: %v", table, got)
			}
			if len(gameRows(t, conn, table, other.id)) == 0 {
				t.Errorf("%s of another game went with them", table)
			}
		} else if !slices.Equal(got, before[table]) {
			t.Errorf("%s after removing the stars:\n got %v\nwant %v", table, got, before[table])
		}
	}
}

// TestStateAsOfTurn checks the state of a game at a turn is, for each thing,
// the latest row that is not after the turn: a turn stores only what changed
// in it, and what it did not change is read from an earlier turn.
func TestStateAsOfTurn(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	g := seedGame(t, conn, p) // turns 0 and 1 each have a row for everything
	release(t, conn, g, p.gm)
	insert(t, conn, "turn", row{"game_id": g.id, "turn_no": 2})

	// Turn 2 changes four things of species 1 and nothing else: its ship
	// moves and unloads its cargo, it builds a second ship, and it ends its
	// alliance.
	sp := row{"game_id": g.id, "turn_no": 2, "species_id": g.species1}
	insert(t, conn, "world_ship", sp.with(row{"idx": 0, "name": "Scout", "x": 9}))
	insert(t, conn, "world_ship_item", sp.with(row{"idx": 0, "item": 4, "quantity": 0}))
	insert(t, conn, "world_ship", sp.with(row{"idx": 1, "name": "Hauler", "x": 5}))
	insert(t, conn, "world_species_ally", sp.with(row{"ally_id": g.species2, "is_active": 0}))

	s1, s2 := fmt.Sprint(g.species1), fmt.Sprint(g.species2)
	for _, c := range []struct {
		table, cols string
		want        [3][]string // at turns 0, 1 and 2
	}{
		{"world_ship", "species_id, idx, name, x, turn_no", [3][]string{
			{s1 + "|0|Scout|0|0", s2 + "|0|Scout|0|0"},
			{s1 + "|0|Scout|1|1", s2 + "|0|Scout|1|1"},
			{s1 + "|0|Scout|9|2", s1 + "|1|Hauler|5|2", s2 + "|0|Scout|1|1"},
		}},
		{"world_ship_item", "species_id, idx, item, quantity", [3][]string{
			{s1 + "|0|4|2", s2 + "|0|4|2"},
			{s1 + "|0|4|3", s2 + "|0|4|3"},
			{s1 + "|0|4|0", s2 + "|0|4|3"},
		}},
		{"world_species_ally", "species_id, ally_id, is_active", [3][]string{
			{s1 + "|" + s2 + "|1"},
			{s1 + "|" + s2 + "|1"},
			{s1 + "|" + s2 + "|0"},
		}},
		{"world_planet", "x, y, z, orbit, mining_difficulty", [3][]string{{"1|2|3|1|100"}, {"1|2|3|1|101"}, {"1|2|3|1|101"}}},
		{"world_species", "species_id, name, econ_units", [3][]string{
			{s1 + "|Species 1|0", s2 + "|Species 2|0"},
			{s1 + "|Species 1|10", s2 + "|Species 2|10"},
			{s1 + "|Species 1|10", s2 + "|Species 2|10"},
		}},
	} {
		for turn, want := range c.want {
			if got := asOf(t, conn, c.table, c.cols, g.id, turn); !slices.Equal(got, want) {
				t.Errorf("%s as of turn %d:\n got %v\nwant %v", c.table, turn, got, want)
			}
		}
	}

	// Every dated table answers the same question the same way: turn 2 left
	// the others alone, so as of turn 2 they are as of turn 1, and as of a
	// turn far ahead they are as of turn 2.
	for _, table := range datedTables(t, conn) {
		at1, at2, later := asOf(t, conn, table, "*", g.id, 1), asOf(t, conn, table, "*", g.id, 2), asOf(t, conn, table, "*", g.id, 99)
		if len(at1) == 0 {
			t.Errorf("%s has no rows as of turn 1", table)
		}
		changed := table == "world_ship" || table == "world_ship_item" || table == "world_species_ally"
		if !changed && !slices.Equal(at2, at1) {
			t.Errorf("%s as of turn 2, which did not change it:\n got %v\nwant %v", table, at2, at1)
		}
		if !slices.Equal(later, at2) {
			t.Errorf("%s as of turn 99:\n got %v\nwant %v", table, later, at2)
		}
	}

	// What belongs to one turn is not carried into the next.
	for _, table := range []string{"world_species_log", "world_transaction", "world_location", "world_report"} {
		if got := rows(t, conn, "SELECT * FROM "+table+" WHERE game_id = ? AND turn_no = 2", g.id); len(got) != 0 {
			t.Errorf("%s of turn 2: %v", table, got)
		}
	}
	if got, want := rows(t, conn, `SELECT number FROM world_message WHERE game_id = ? AND turn_no <= 1 ORDER BY number`, g.id), []string{"1", "2"}; !slices.Equal(got, want) {
		t.Errorf("messages as of turn 1: %v, want %v", got, want)
	}

	refusedInsert(t, conn, "a second row for one ship in one turn", "world_ship", sp.with(row{"idx": 0}))
	refusedInsert(t, conn, "a message number used again in a later turn", "world_message", row{"game_id": g.id, "turn_no": 2, "number": 1})
}

// TestDiscardAndRelease checks a run's candidate is the open turn's rows:
// discarding it deletes them and leaves the state exactly as it was released,
// with the run's record kept, and releasing it is one change to the turn.
func TestDiscardAndRelease(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	g := seedGame(t, conn, p)
	turnRows := func(table string, turn int) []string {
		out := rows(t, conn, "SELECT * FROM "+table+" WHERE game_id = ? AND turn_no = ?", g.id, turn)
		slices.Sort(out)
		return out
	}
	// What players read: only released turns.
	reports := `SELECT r.turn_no, r.body FROM world_report r JOIN turn t ON t.game_id = r.game_id AND t.turn_no = r.turn_no
		WHERE r.game_id = ? AND r.species_id = ? AND t.released_at IS NOT NULL ORDER BY r.turn_no`
	if got, want := rows(t, conn, reports, g.id, g.species1), []string{"0|report 1 of turn 0"}; !slices.Equal(got, want) {
		t.Errorf("reports a player can read before turn 1 is released: %v, want %v", got, want)
	}

	released := map[string][]string{}
	for _, table := range turnTables(t, conn) {
		released[table] = turnRows(table, 0)
		if len(released[table]) == 0 || len(turnRows(table, 1)) == 0 {
			t.Fatalf("seedGame left %s without rows for turn 0 or turn 1", table)
		}
	}
	state := map[string][]string{}
	for _, table := range datedTables(t, conn) {
		state[table] = asOf(t, conn, table, "*", g.id, 0)
		if slices.Equal(asOf(t, conn, table, "*", g.id, 1), state[table]) {
			t.Fatalf("seedGame's candidate does not change %s", table)
		}
	}

	// Discard run 1.
	for _, table := range turnTables(t, conn) {
		run(t, conn, "DELETE FROM "+table+" WHERE game_id = ? AND turn_no = 1", g.id)
	}
	run(t, conn, `UPDATE turn_run SET is_active = 0 WHERE game_id = ? AND turn_no = 1 AND run_no = 1`, g.id)
	for _, table := range turnTables(t, conn) {
		if got := turnRows(table, 0); !slices.Equal(got, released[table]) {
			t.Errorf("%s of turn 0 after the discard:\n got %v\nwant %v", table, got, released[table])
		}
	}
	for _, table := range datedTables(t, conn) {
		if got := asOf(t, conn, table, "*", g.id, 1); !slices.Equal(got, state[table]) {
			t.Errorf("%s as of turn 1 after the discard:\n got %v\nwant the state as released %v", table, got, state[table])
		}
	}
	if got, want := rows(t, conn, `SELECT run_no, ended_at, is_active FROM turn_run WHERE game_id = ?`, g.id), []string{"1|2026-12-02T00:00:00Z|0"}; !slices.Equal(got, want) {
		t.Errorf("runs after the discard: %v, want %v", got, want)
	}
	if got := rows(t, conn, `SELECT species_id FROM turn_run_orders WHERE game_id = ? AND run_no = 1`, g.id); len(got) != 2 {
		t.Errorf("the discarded run's orders: %v, want both species'", got)
	}
	if broken := rows(t, conn, `PRAGMA foreign_key_check`); len(broken) != 0 {
		t.Errorf("foreign key check: %v", broken)
	}

	// Run 2 makes a new candidate, and is released.
	insert(t, conn, "turn_run", row{"game_id": g.id, "turn_no": 1, "run_no": 2, "is_active": 1,
		"started_by": p.gm, "ended_at": "2026-12-03T00:00:00Z"})
	seedTurn(t, conn, g, 1)
	if got := rows(t, conn, reports, g.id, g.species1); len(got) != 1 {
		t.Errorf("reports a player can read while run 2 waits for review: %v", got)
	}
	release(t, conn, g, p.gm)
	if got, want := rows(t, conn, reports, g.id, g.species1), []string{"0|report 1 of turn 0", "1|report 1 of turn 1"}; !slices.Equal(got, want) {
		t.Errorf("reports a player can read after the release: %v, want %v", got, want)
	}
	if got, want := rows(t, conn, `SELECT r.run_no FROM turn t JOIN turn_run r ON r.game_id = t.game_id AND r.turn_no = t.turn_no
		WHERE t.game_id = ? AND t.turn_no = 1 AND t.released_at IS NOT NULL AND r.is_active = 1`, g.id), []string{"2"}; !slices.Equal(got, want) {
		t.Errorf("the run turn 1 was released from: %v, want %v", got, want)
	}
	insert(t, conn, "turn", row{"game_id": g.id, "turn_no": 2}) // the next turn opens
}

// TestTurnRules checks the rules the schema holds about turns, runs and
// orders.
func TestTurnRules(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	g, other := seedGame(t, conn, p), seedGame(t, conn, p)

	refused(t, conn, "a second open turn",
		`INSERT INTO turn (game_id, turn_no) VALUES (?, 2)`, g.id)
	refused(t, conn, "a turn of a game that does not exist",
		`INSERT INTO turn (game_id, turn_no) VALUES (9999, 0)`)

	// A turn has one active run: run 1 must be discarded before run 2 starts.
	// A run is running until it has an end time.
	runColumns := `INSERT INTO turn_run (game_id, turn_no, run_no, seed, engine_version, is_active, started_by, started_at, ended_at) `
	refused(t, conn, "a second active run of a turn",
		runColumns+`VALUES (?, 1, 2, '1', 'v', 1, ?, 'now', 'now')`, g.id, p.gm)
	run(t, conn, `UPDATE turn_run SET is_active = 0 WHERE game_id = ?`, g.id)
	run(t, conn, runColumns+`VALUES (?, 1, 2, '1', 'v', 1, ?, 'now', NULL)`, g.id, p.gm)
	refused(t, conn, "a second run of a game while one is running",
		runColumns+`VALUES (?, 1, 3, '1', 'v', 0, ?, 'now', NULL)`, g.id, p.gm)
	run(t, conn, runColumns+`VALUES (?, 1, 2, '1', 'v', 0, ?, 'now', NULL)`, other.id, p.gm) // another game may run
	run(t, conn, `UPDATE turn_run SET ended_at = 'now', is_active = 0 WHERE game_id = ? AND run_no = 2`, g.id)
	run(t, conn, runColumns+`VALUES (?, 1, 3, '1', 'v', 1, ?, 'now', NULL)`, g.id, p.gm)
	refused(t, conn, "a run of a turn the game does not have",
		runColumns+`VALUES (?, 7, 1, '1', 'v', 0, ?, 'now', 'now')`, g.id, p.gm)

	runOrders := `INSERT INTO turn_run_orders (game_id, turn_no, run_no, species_id, revision_no, default_body) `
	refused(t, conn, "run orders from a revision that does not exist",
		runOrders+`VALUES (?, 1, 3, ?, 2, NULL)`, g.id, g.species1)
	refused(t, conn, "run orders from another species' revision",
		runOrders+`VALUES (?, 1, 3, ?, 1, NULL)`, g.id, g.species2)
	refused(t, conn, "default run orders for a species the game does not have",
		runOrders+`VALUES (?, 1, 3, 9999, NULL, x'00')`, g.id)
	run(t, conn, runOrders+`VALUES (?, 1, 3, ?, 1, NULL)`, g.id, g.species1)
	refused(t, conn, "removing a revision a run was given",
		`DELETE FROM orders_revision WHERE game_id = ?`, g.id)
	refused(t, conn, "removing a species that has orders and a place in the world",
		`DELETE FROM species WHERE id = ?`, g.species1)

	refused(t, conn, "orders for a turn the game does not have",
		`INSERT INTO orders_draft (game_id, turn_no, species_id, body, saved_at) VALUES (?, 7, ?, x'', 'now')`, g.id, g.species2)
	refused(t, conn, "the same revision twice",
		`INSERT INTO orders_revision (game_id, turn_no, species_id, revision_no, body, by_gamemaster, submitted_by, submitted_at)
		VALUES (?, 1, ?, 1, x'', 1, ?, 'now')`, g.id, g.species1, p.gm)
}

// TestSpeciesRules checks the rules the schema holds about species and the
// accounts that play them: control of a species passes to another account
// from a turn on, and the species keeps what is its own.
func TestSpeciesRules(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	g := seedGame(t, conn, p) // turn 0 released, turn 1 open: p.player plays species 1, p.other species 2
	game := row{"game_id": g.id}
	players := func(turn int) []string {
		return asOf(t, conn, "species_player", "species_id, account_id, state, is_active", g.id, turn)
	}
	s1, s2 := fmt.Sprint(g.species1), fmt.Sprint(g.species2)

	// An invitation makes a species with no number yet; several may have
	// none. A declined one is kept, with no account playing it.
	invited := insert(t, conn, "species", game)
	insert(t, conn, "species", game)
	refusedInsert(t, conn, "a second species 1 in a game", "species", game.with(row{"species_no": 1}))
	refusedInsert(t, conn, "a species in no game", "species", row{"game_id": 9999})
	insert(t, conn, "species_player", game.with(row{"species_id": invited, "turn_no": 1, "account_id": p.gm, "state": "invited", "is_active": 1}))
	run(t, conn, `UPDATE species_player SET state = 'declined', is_active = 0 WHERE species_id = ?`, invited)

	// In turn 1 species 1 passes from p.player to p.gm. A second change in
	// the turn replaces the turn's row.
	passed := game.with(row{"species_id": g.species1, "turn_no": 1, "account_id": p.gm, "state": "active", "is_active": 1})
	insert(t, conn, "species_player", passed)
	refusedInsert(t, conn, "a second row for one species in one turn", "species_player", passed.with(row{"account_id": p.other}))

	want0 := []string{
		fmt.Sprintf("%s|%d|active|1", s1, p.player),
		fmt.Sprintf("%s|%d|active|1", s2, p.other),
	}
	want1 := []string{
		fmt.Sprintf("%s|%d|active|1", s1, p.gm),
		fmt.Sprintf("%s|%d|active|1", s2, p.other),
		fmt.Sprintf("%d|%d|declined|0", invited, p.gm),
	}
	if got := players(0); !slices.Equal(got, want0) {
		t.Errorf("who plays as of turn 0:\n got %v\nwant %v", got, want0)
	}
	if got := players(1); !slices.Equal(got, want1) {
		t.Errorf("who plays as of turn 1:\n got %v\nwant %v", got, want1)
	}

	// The species kept its number, its orders and its ships, and the new
	// account is the one that finds them.
	mine := `SELECT s.species_no, r.revision_no, w.name FROM species_player sp
		JOIN species s ON s.id = sp.species_id
		JOIN orders_revision r ON r.game_id = s.game_id AND r.species_id = s.id
		JOIN world_ship w ON w.game_id = s.game_id AND w.species_id = s.id AND w.turn_no = 0
		WHERE sp.game_id = ?1 AND sp.account_id = ?2 AND sp.is_active = 1 AND sp.turn_no =
		  (SELECT MAX(turn_no) FROM species_player WHERE game_id = sp.game_id AND species_id = sp.species_id AND turn_no <= ?3)`
	if got, want := rows(t, conn, mine, g.id, p.gm, 1), []string{"1|1|Scout"}; !slices.Equal(got, want) {
		t.Errorf("what the new account plays as of turn 1: %v, want %v", got, want)
	}
	if got := rows(t, conn, mine, g.id, p.player, 1); len(got) != 0 {
		t.Errorf("what the old account plays as of turn 1: %v", got)
	}
	if got, want := rows(t, conn, mine, g.id, p.player, 0), []string{"1|1|Scout"}; !slices.Equal(got, want) {
		t.Errorf("what the old account played as of turn 0: %v, want %v", got, want)
	}

	refused(t, conn, "a request for a species that does not exist",
		`INSERT INTO species_request (species_id, name, homeworld, govt_name, govt_type, ml, gv, ls, bi, note, updated_at)
		VALUES (9999, '', '', '', '', 1, 1, 1, 1, '', 'now')`)
	refused(t, conn, "two requests for one species",
		`INSERT INTO species_request (species_id, name, homeworld, govt_name, govt_type, ml, gv, ls, bi, note, updated_at)
		VALUES (?, '', '', '', '', 1, 1, 1, 1, '', 'now')`, g.species1)

	// Every column that names an account names a real one.
	for _, c := range []string{"game.created_by", "game_manager.account_id", "species_player.account_id",
		"turn.released_by", "orders_revision.submitted_by", "turn_run.started_by"} {
		table, col, _ := strings.Cut(c, ".")
		refused(t, conn, c+" naming no account", "UPDATE "+table+" SET "+col+" = 9999")
	}

	// An account a game names cannot be deleted, nor a species that has
	// played.
	refused(t, conn, "deleting an account that plays in a game", `DELETE FROM account WHERE id = ?`, p.other)
	refused(t, conn, "deleting an account that used to play in a game", `DELETE FROM account WHERE id = ?`, p.player)
	run(t, conn, `UPDATE game_manager SET is_active = 0 WHERE game_id = ?`, g.id)
	refused(t, conn, "deleting an account that ran a game", `DELETE FROM account WHERE id = ?`, p.gm)
	refused(t, conn, "deleting a species an account was invited to play", `DELETE FROM species WHERE id = ?`, invited)
}

// TestKnowledgeByTurn checks the turn a species first knew something is the
// first released turn a relation holds in: what is only in the open turn, a
// run's candidate, is not known yet.
func TestKnowledgeByTurn(t *testing.T) {
	t.Parallel()
	conn, p := gamesDB(t)
	g := seedGame(t, conn, p) // at turns 0 and 1: species 1 has visited 1 2 3 and met species 2

	// In turn 1 species 1 also visits 4 5 6, and species 2 meets species 1
	// and visits 1 2 3.
	insert(t, conn, "world_system", row{"game_id": g.id, "x": 4, "y": 5, "z": 6})
	holds := row{"game_id": g.id, "turn_no": 1, "is_active": 1}
	insert(t, conn, "world_system_visit", holds.with(row{"species_id": g.species1, "x": 4, "y": 5, "z": 6}))
	insert(t, conn, "world_system_visit", holds.with(row{"species_id": g.species2, "x": 1, "y": 2, "z": 3}))
	insert(t, conn, "world_species_contact", holds.with(row{"species_id": g.species2, "contact_id": g.species1}))

	visits := `SELECT s.species_no, v.x, v.y, v.z, MIN(v.turn_no) FROM world_system_visit v
		JOIN turn t ON t.game_id = v.game_id AND t.turn_no = v.turn_no
		JOIN species s ON s.id = v.species_id
		WHERE v.game_id = ? AND v.is_active = 1 AND t.released_at IS NOT NULL
		GROUP BY s.species_no, v.x, v.y, v.z ORDER BY s.species_no, v.x`
	contacts := `SELECT s.species_no, o.species_no, MIN(c.turn_no) FROM world_species_contact c
		JOIN turn t ON t.game_id = c.game_id AND t.turn_no = c.turn_no
		JOIN species s ON s.id = c.species_id JOIN species o ON o.id = c.contact_id
		WHERE c.game_id = ? AND c.is_active = 1 AND t.released_at IS NOT NULL
		GROUP BY s.species_no, o.species_no ORDER BY s.species_no`

	if got, want := rows(t, conn, visits, g.id), []string{"1|1|2|3|0"}; !slices.Equal(got, want) {
		t.Errorf("visits before turn 1 is released: %v, want %v", got, want)
	}
	if got, want := rows(t, conn, contacts, g.id), []string{"1|2|0"}; !slices.Equal(got, want) {
		t.Errorf("contacts before turn 1 is released: %v, want %v", got, want)
	}

	release(t, conn, g, p.gm)
	if got, want := rows(t, conn, visits, g.id), []string{"1|1|2|3|0", "1|4|5|6|1", "2|1|2|3|1"}; !slices.Equal(got, want) {
		t.Errorf("visits after turn 1 is released: %v, want %v", got, want)
	}
	if got, want := rows(t, conn, contacts, g.id), []string{"1|2|0", "2|1|1"}; !slices.Equal(got, want) {
		t.Errorf("contacts after turn 1 is released: %v, want %v", got, want)
	}
}
