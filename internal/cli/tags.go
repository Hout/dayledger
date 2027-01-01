package cli

import (
	"strconv"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/store"
)

func (a *app) tagsCommand() *cobra.Command {
	return a.journalCommand("tags", "List all tags with counts", cobra.NoArgs, nil,
		func(j journal, _ *cobra.Command, _ []string) error {
			tags, err := j.store.AllTags()
			for _, row := range tags {
				j.echo(row.Tag + "  (" + strconv.Itoa(row.Count) + ")")
			}
			return err
		})
}

func plural(count int, one, many string) string {
	if count == 1 {
		return "1 " + one
	}
	return strconv.Itoa(count) + " " + many
}

func (j journal) renameTag(cmd *cobra.Command, args []string) error {
	old, err := parse.NormalizeTag(args[0])
	if err != nil {
		return err
	}
	updated, err := parse.NormalizeTag(args[1])
	if err != nil {
		return err
	}
	merge, dryRun := flagSet(cmd, "merge"), flagSet(cmd, "dry-run")
	var result store.TagRename
	var backup, verb string
	if dryRun {
		verb = "would rename"
		result, err = j.store.RenameTags(old, updated, merge, true)
	} else {
		verb = "renamed"
		result, backup, err = j.store.RenameTagsWithBackup(j.cfg, old, updated, merge, clock.Now())
	}
	if err != nil {
		return err
	}
	summary := verb + " #" + old + " -> #" + updated + ": " + plural(result.Entries, "entry", "entries") +
		", " + plural(result.Todos, "todo", "todos")
	if result.DeletedEntries > 0 {
		summary += " (including " + plural(result.DeletedEntries, "deleted entry", "deleted entries") + ")"
	}
	j.echo(summary)
	if backup != "" {
		j.echo("backup: " + backup)
	}
	return nil
}

func (a *app) tagCommand() *cobra.Command {
	rename := a.journalCommand("rename old new", "Rename a tag in all entries and todos", cobra.ExactArgs(2),
		[]string{"old", "new"}, func(j journal, cmd *cobra.Command, args []string) error { return j.renameTag(cmd, args) })
	rename.Flags().Bool("merge", false, "Allow an existing new tag")
	rename.Flags().Bool("dry-run", false, "Only count the changes")
	return group("tag", "Rename or merge a tag", rename)
}
