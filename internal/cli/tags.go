package cli

import (
	"strconv"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/store"
	"github.com/Hout/dayledger/internal/views"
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

func (a *app) subjectsCommand() *cobra.Command {
	cmd := a.journalCommand("subjects", "List subjects with entry counts", cobra.NoArgs, nil,
		func(j journal, cmd *cobra.Command, _ []string) error {
			subjects, err := j.store.Subjects()
			if err != nil {
				return err
			}
			if flagSet(cmd, "json") {
				out := []views.Subject{}
				for _, row := range subjects {
					out = append(out, views.Subject{Subject: row.Subject, Entries: row.Count, Last: row.Last})
				}
				return j.emitJSON(out)
			}
			for _, row := range subjects {
				j.echo(row.Subject + "  (" + strconv.Itoa(row.Count) + ", last " + j.cfg.FmtISODate(row.Last) + ")")
			}
			return nil
		})
	cmd.Flags().Bool("json", false, "Output JSON")
	return cmd
}
