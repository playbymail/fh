package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"
	"github.com/playbymail/fh/internal/data/store"
	"golang.org/x/term"
)

// newCreateAccountCmd builds "create account": add an account to the fh serve
// database (#79). It is how the first administrator is made. The password is
// read from the terminal, or from the first line of stdin, never from a flag.
func newCreateAccountCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("account").SetParent(parent)
	db := fs.StringLong("db", "", "Path to the server's SQLite database (created if missing)")
	username := fs.StringLong("username", "", "Username the account signs in with")
	displayName := fs.StringLong("display-name", "", "Display name (default: the username)")
	email := fs.StringLong("email", "", "Optional email address")
	admin := fs.BoolLong("admin", "Give the account the administrator role")
	gm := fs.BoolLong("gamemaster", "Give the account the gamemaster role")
	return &ff.Command{
		Name:      "account",
		Usage:     "fh create account --db PATH --username NAME [--admin] [--gamemaster] < password",
		ShortHelp: "Create an fh serve account, such as the first administrator",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(fs, "db", "username"); err != nil {
				return err
			}
			if *db == store.MemoryDB {
				return errors.New("an account in an in-memory database would be lost when this command exits; use a file")
			}
			password, err := readPassword(os.Stdin, os.Stderr)
			if err != nil {
				return err
			}
			st, err := store.OpenServerStore(*db)
			if err != nil {
				return fmt.Errorf("open %s: %w", *db, err)
			}
			defer st.Close()
			_, err = st.CreateAccount(ctx, store.Account{
				Username:      *username,
				DisplayName:   *displayName,
				Email:         *email,
				Administrator: *admin,
				Gamemaster:    *gm,
			}, password)
			if err != nil {
				return err
			}
			var roles []string
			if *admin {
				roles = append(roles, "administrator")
			}
			if *gm {
				roles = append(roles, "gamemaster")
			}
			if len(roles) == 0 {
				roles = append(roles, "account holder")
			}
			fmt.Printf("fh: created account %s (%s)\n", *username, strings.Join(roles, ", "))
			return nil
		},
	}
}

// readPassword reads a new password. From a terminal it asks twice without
// echoing; otherwise it reads the first line of in.
func readPassword(in *os.File, prompt io.Writer) (string, error) {
	fd := int(in.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !(errors.Is(err, io.EOF) && line != "") {
			return "", fmt.Errorf("read password from stdin: %w", err)
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(prompt, "Password: ")
	p1, err := term.ReadPassword(fd)
	fmt.Fprintln(prompt)
	if err != nil {
		return "", err
	}
	fmt.Fprint(prompt, "Repeat password: ")
	p2, err := term.ReadPassword(fd)
	fmt.Fprintln(prompt)
	if err != nil {
		return "", err
	}
	if string(p1) != string(p2) {
		return "", errors.New("the passwords do not match")
	}
	return string(p1), nil
}
