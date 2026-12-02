package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/peterbourgon/ff/v4"
	"github.com/playbymail/fh/internal/data/serverdb"
	"golang.org/x/term"
)

// newCreateDatabaseCmd builds "create database": create and initialize the
// persistent database fh serve keeps everything in (#79), serverdb.DatabaseName
// in an existing, writable directory. fh never creates the directory.
func newCreateDatabaseCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("database").SetParent(parent)
	path := fs.StringLong("db-path", "", "Directory holding the server's database (must exist and be writable)")
	return &ff.Command{
		Name:      "database",
		Usage:     "fh create database --db-path DIR",
		ShortHelp: "Create the fh serve database",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(fs, "db-path"); err != nil {
				return err
			}
			st, err := serverdb.Create(*path)
			if err != nil {
				return err
			}
			defer st.Close()
			version, err := st.SchemaVersion(ctx)
			if err != nil {
				return err
			}
			fmt.Printf("fh: created database %s (schema version %s)\n", filepath.Join(*path, serverdb.DatabaseName), version)
			return nil
		},
	}
}

// newCreateAccountCmd builds "create account": add an account to the fh serve
// database (#79). It is how the first administrator is made. The password is
// read from the terminal, or from the first line of stdin, never from a flag.
func newCreateAccountCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("account").SetParent(parent)
	path := fs.StringLong("db-path", "", "Directory holding the server's database (made by fh create database)")
	username := fs.StringLong("username", "", "Username the account signs in with")
	displayName := fs.StringLong("display-name", "", "Display name (default: the username)")
	email := fs.StringLong("email", "", "Optional email address")
	admin := fs.BoolLong("admin", "Give the account the administrator role")
	gm := fs.BoolLong("gamemaster", "Give the account the gamemaster role")
	return &ff.Command{
		Name:      "account",
		Usage:     "fh create account --db-path DIR --username NAME [--admin] [--gamemaster] < password",
		ShortHelp: "Create an fh serve account, such as the first administrator",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(fs, "db-path", "username"); err != nil {
				return err
			}
			password, err := readPassword(os.Stdin, os.Stderr)
			if err != nil {
				return err
			}
			st, err := serverdb.Open(*path)
			if err != nil {
				return err
			}
			defer st.Close()
			_, err = st.CreateAccount(ctx, serverdb.NoAccount, serverdb.Account{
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
