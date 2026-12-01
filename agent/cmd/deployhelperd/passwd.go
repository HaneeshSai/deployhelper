package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"deployhelper/agent/internal/db"
	"deployhelper/agent/internal/layout"
	"deployhelper/agent/internal/ownerauth"
	"deployhelper/agent/internal/privileged"
)

// runPasswd sets or resets the owner password from the command line, which is
// also how the installer applies the password you give it:
//
//	deployhelperd passwd                 asks for it (twice, nothing echoed)
//	deployhelperd passwd --stdin         reads one line from standard input
//	deployhelperd passwd --password pw   takes it from the command line (visible in `ps`)
//
// It writes straight to the agent's database, so it works whether or not the
// agent is running, and signs every browser out.
func runPasswd(args []string, in io.Reader, out io.Writer) int {
	fs := flag.NewFlagSet("passwd", flag.ContinueOnError)
	fs.SetOutput(out)
	pw := fs.String("password", "", "the new password (visible to other users while it runs; prefer the prompt or --stdin)")
	stdin := fs.Bool("stdin", false, "read the password from one line of standard input")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	password := *pw
	switch {
	case password != "":
	case *stdin:
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(out, "error: no password on standard input")
			return 1
		}
		password = strings.TrimRight(line, "\r\n")
	default:
		first, err := promptPassword(out, "New password: ")
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
			return 1
		}
		again, err := promptPassword(out, "Repeat it:   ")
		if err != nil {
			fmt.Fprintf(out, "error: %v\n", err)
			return 1
		}
		if first != again {
			fmt.Fprintln(out, "error: the two passwords differ")
			return 1
		}
		password = first
	}
	if err := ownerauth.ValidPassword(password); err != nil {
		fmt.Fprintf(out, "error: %v\n", err)
		return 1
	}

	dataDir, err := filepath.Abs(getenv("DEPLOYHELPER_DATA_DIR", "./data"))
	if err != nil {
		fmt.Fprintf(out, "error: data dir: %v\n", err)
		return 1
	}
	paths, err := layout.New(dataDir, getenv("DEPLOYHELPER_APPS_DIR", layout.DefaultAppsDir(dataDir, privileged.IsRoot())))
	if err != nil {
		fmt.Fprintf(out, "error: %v\n", err)
		return 1
	}
	if err := paths.Ensure(); err != nil {
		fmt.Fprintf(out, "error: %v\n", err)
		return 1
	}
	database, err := db.Open(filepath.Join(paths.Data, "deployhelper.db"))
	if err != nil {
		fmt.Fprintf(out, "error: open database: %v\n", err)
		return 1
	}
	defer database.Close()
	owner, err := ownerauth.Open(database.DB, paths.Data)
	if err != nil {
		fmt.Fprintf(out, "error: %v\n", err)
		return 1
	}
	if err := owner.Set(context.Background(), password); err != nil {
		fmt.Fprintf(out, "error: %v\n", err)
		return 1
	}
	fmt.Fprintln(out, "Password set. Everyone who was signed in has been signed out.")
	return 0
}

func main_passwd() int { return runPasswd(os.Args[2:], os.Stdin, os.Stderr) }
