package cli

import (
	"errors"
	"io/fs"
	"os"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pathy"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/trust"
)

const databaseName = "dayledger.db"

// locate returns the journal directory; discovered means the user did not name it.
func (a *app) locate() (dir string, discovered bool, err error) {
	if a.dir != nil {
		return pathy.ExpandUser(pathy.Clean(*a.dir)), false, nil
	}
	if named := os.Getenv("DAYLEDGER_DIR"); named != "" {
		return pathy.ExpandUser(pathy.Clean(named)), false, nil
	}
	wd, err := os.Getwd()
	return config.FindDataDir(wd), true, err
}

func (a *app) configPath() string {
	if a.config == nil {
		return ""
	}
	return pathy.Clean(*a.config)
}

func existingAncestor(path string) string {
	for path != pathy.Parent(path) {
		path = pathy.Parent(path)
		if _, err := os.Stat(path); err == nil {
			break
		}
	}
	return path
}

// recordNew trusts a journal we are about to create, unless creating it is bound to
// fail.
func recordNew(dir string, required bool) error {
	if !writable(existingAncestor(pathy.Absolute(dir))) {
		return nil
	}
	err := trust.Add(dir)
	// A named journal works without the trust list.
	if !required && errs.Is(err, errs.Input) {
		return nil
	}
	return err
}

func requireTrusted(dir string) error {
	trusted, err := trust.IsTrusted(dir)
	if err != nil {
		return err
	}
	if !trusted {
		return errs.Invalid("Untrusted journal at " + dir + ". If it is yours, run 'dayledger trust'; otherwise use --dir.")
	}
	return trust.CheckOwner(dir)
}

// createDir creates a missing journal directory, keeping its contents out of git.
func createDir(dir string) error {
	cannot := func(err error) error {
		if err == nil {
			return nil
		}
		return errs.Invalid("Cannot create journal directory " + dir + ": " + err.Error())
	}
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return nil
	}
	if err := os.MkdirAll(pathy.Parent(dir), 0o777); err != nil { //nolint:gosec // as usual, the umask applies
		return cannot(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		if info, statErr := os.Stat(dir); errors.Is(err, fs.ErrExist) && statErr == nil && info.IsDir() {
			return nil
		}
		return cannot(err)
	}
	//nolint:gosec // an ordinary file, the folder above it is private
	return cannot(os.WriteFile(pathy.Join(dir, ".gitignore"), []byte("*\n"), 0o666))
}

// journalDir checks trust, loads the config and creates the directory, in that
// order.
func (a *app) journalDir() (string, config.Config, error) {
	var cfg config.Config
	dir, discovered, err := a.locate()
	if err != nil {
		return dir, cfg, err
	}
	present := pathy.Exists(dir)
	if present && discovered {
		if err := requireTrusted(dir); err != nil {
			return dir, cfg, err
		}
	}
	if cfg, err = config.Load(dir, a.configPath()); err != nil {
		return dir, cfg, err
	}
	for _, warning := range cfg.Warnings {
		a.warn("warning: " + warning)
	}
	// Record before creating, so a parallel first run never sees an untrusted directory.
	if !present {
		if err := recordNew(dir, discovered); err != nil {
			return dir, cfg, err
		}
	}
	if err := createDir(dir); err != nil {
		return dir, cfg, err
	}
	// Again: someone else may have created it since we looked.
	if discovered {
		err = trust.CheckOwner(dir)
	}
	return dir, cfg, err
}

// journal is an open journal.
type journal struct {
	*app
	cfg   config.Config
	store *store.Store
}

// open opens the journal, creating it if needed; the caller closes the store.
func (a *app) open() (journal, error) {
	dir, cfg, err := a.journalDir()
	if err != nil {
		return journal{}, err
	}
	path := pathy.Join(dir, databaseName)
	if _, err := os.Stat(path); err != nil {
		a.warn("note: creating new journal in " + dir)
	}
	s, err := store.Connect(path)
	if err != nil {
		return journal{}, err
	}
	if err := s.Init(); err != nil {
		_ = s.Close()
		return journal{}, err
	}
	return journal{a, cfg, s}, nil
}

// journalCommand is a command that works on the open journal.
func (a *app) journalCommand(
	use, short string, count cobra.PositionalArgs, names []string,
	run func(journal, *cobra.Command, []string) error,
) *cobra.Command {
	return a.command(use, short, count, names, func(cmd *cobra.Command, args []string) error {
		j, err := a.open()
		if err != nil {
			return err
		}
		defer func() { _ = j.store.Close() }()
		return run(j, cmd, args)
	})
}

func (a *app) trustCommand() *cobra.Command {
	// Runs before anything in the journal is read.
	return a.command("trust", "Allow use of the journal found from this directory", cobra.NoArgs, nil,
		func(*cobra.Command, []string) error {
			dir, _, err := a.locate()
			if err != nil {
				return err
			}
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				return errs.NotFoundf("%s", "No journal at "+dir)
			}
			if err := trust.CheckOwner(dir); err != nil {
				return err
			}
			if err := trust.Add(dir); err != nil {
				return err
			}
			a.echo("trusted " + pathy.Resolve(dir))
			return nil
		})
}
