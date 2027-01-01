package cli

import (
	"strconv"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/clock"
	"github.com/Hout/dayledger/internal/config"
	"github.com/Hout/dayledger/internal/errs"
	"github.com/Hout/dayledger/internal/parse"
	"github.com/Hout/dayledger/internal/pytext"
	"github.com/Hout/dayledger/internal/strftime"
)

// oneSource refuses entry text given in more than one way.
func oneSource(given ...bool) error {
	sources := 0
	for _, used := range given {
		if used {
			sources++
		}
	}
	if sources > 1 {
		return errs.Inputf("Provide entry text via one of: argument, --text, or --editor")
	}
	return nil
}

// addText is the text to add, and its draft if it was typed in an editor.
func (a *app) addText(cmd *cobra.Command, args []string) (text string, typed *draft, err error) {
	option, editing := given(cmd, "text"), flagSet(cmd, "editor")
	if err := oneSource(len(args) > 0, option != nil, editing); err != nil {
		return "", nil, err
	}
	switch {
	case editing:
		if typed, err = a.editText("", nil); err == nil {
			text = typed.text
		}
	case option != nil && *option == "-":
		text, err = a.readStdin()
	case option != nil:
		text = *option
	case len(args) > 0:
		text = args[0]
	default:
		// Only read stdin as a fallback: it may belong to a surrounding shell loop.
		text, err = a.pipedStdin()
	}
	if err == nil && pytext.Strip(text) == "" {
		err = errs.Inputf("Entry text is required")
		if typed != nil {
			typed.discard()
		}
	}
	return text, typed, err
}

func (j journal) add(cmd *cobra.Command, args []string) error {
	// Validate options first so a bad --at/--tz cannot discard text typed in the editor.
	cfg := j.cfg
	var err error
	if zone := option(cmd, "tz"); zone != "" {
		if cfg, err = cfg.WithZone(zone); err != nil {
			return err
		}
	}
	now := clock.Now().In(cfg.Zone)
	at := option(cmd, "at")
	if at != "" {
		if now, err = cfg.ParseDatetime(at, civil.Of(now)); err != nil {
			return err
		}
	}
	text, typed, err := j.addText(cmd, args)
	if err != nil {
		return err
	}
	// Read the clock again: midnight may have passed while the text was typed.
	saved := clock.Now().In(cfg.Zone)
	if at == "" {
		now = saved
	}
	var notes []string
	entry := parse.Text(text)
	entry.Subject = option(cmd, "subject")
	added, err := j.store.AddEntry(cfg, entry, now, civil.Of(saved), &notes)
	if err := typed.settle(err); err != nil {
		return err
	}
	created := config.ParseUTC(config.UTCISO(now)).In(cfg.Zone)
	j.echo("#" + strconv.FormatInt(added.EntryID, 10) + " " +
		strftime.Format(created, j.cfg.DatetimeFormat) + " " + cfg.TZName)
	j.warnIgnored(text, "")
	j.warnDates(notes)
	j.echoTodos(added.Todos, added.Closed)
	// Read again: the entry may have closed a todo it created.
	rows, err := j.reread(added.Todos, false)
	if err != nil {
		return err
	}
	return j.warnOverload(rows)
}

func (a *app) addCommand() *cobra.Command {
	cmd := a.journalCommand("add [text]", "Add a timestamped entry", cobra.MaximumNArgs(1), []string{"text"},
		func(j journal, cmd *cobra.Command, args []string) error { return j.add(cmd, args) })
	cmd.Flags().String("text", "", "Entry text, or '-' to read stdin")
	cmd.Flags().String("at", "", "Explicit timestamp (ISO 8601 with offset, or configured format)")
	cmd.Flags().String("tz", "", "IANA timezone for this entry (overrides config)")
	cmd.Flags().BoolP("editor", "e", false, "Compose entry in $EDITOR")
	cmd.Flags().String("subject", "", "Subject the entry belongs to")
	return cmd
}
