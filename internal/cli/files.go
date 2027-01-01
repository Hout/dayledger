package cli

import (
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/pathy"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/views"
)

// writeAtomic replaces target with a private file holding content.
func writeAtomic(target, content string) error {
	parent := pathy.Parent(target)
	if err := os.MkdirAll(parent, 0o777); err != nil { //nolint:gosec // as usual, the umask applies
		return err
	}
	handle, err := os.CreateTemp(parent, ".export-*")
	if err != nil {
		return err
	}
	_, err = handle.WriteString(content)
	if closed := handle.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = os.Rename(handle.Name(), target)
	}
	if err != nil {
		_ = os.Remove(handle.Name())
	}
	return err
}

func (j journal) export(cmd *cobra.Command) error {
	content, err := j.store.ExportMarkdown(j.cfg)
	if err != nil {
		return err
	}
	out := given(cmd, "out")
	if out == nil {
		if j.outTTY {
			content = views.Clean(content)
		}
		_, err = io.WriteString(j.out, content)
		return err
	}
	target := pathy.Clean(*out)
	if err := writeAtomic(target, content); err != nil {
		return errs.Invalid("Cannot write " + target + ": " + err.Error())
	}
	return nil
}

func (a *app) exportCommand() *cobra.Command {
	cmd := a.journalCommand("export", "Export journal to Markdown (one-way)", cobra.NoArgs, nil,
		func(j journal, cmd *cobra.Command, _ []string) error { return j.export(cmd) })
	cmd.Flags().String("out", "", "Output path (default stdout)")
	return cmd
}

func (j journal) backup(cmd *cobra.Command, args []string) error {
	force := flagSet(cmd, "force")
	target := store.DefaultBackupPath(j.cfg, clock.Now())
	if len(args) > 0 {
		target = pathy.Clean(args[0])
	} else if pathy.Exists(target) && !force {
		return errs.Invalid("Default backup path exists: " + target + "; pass an explicit path or --force")
	}
	written, err := j.store.Backup(target, force)
	if err == nil {
		j.echo(written)
	}
	return err
}

func (a *app) backupCommand() *cobra.Command {
	cmd := a.journalCommand("backup [path]", "Create a WAL-safe SQLite backup", cobra.MaximumNArgs(1), nil,
		func(j journal, cmd *cobra.Command, args []string) error { return j.backup(cmd, args) })
	cmd.Flags().Bool("force", false, "Overwrite existing backup")
	return cmd
}
