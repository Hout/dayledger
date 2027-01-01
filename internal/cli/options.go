package cli

import (
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Hout/dayledger/internal/pytext"
)

// choice is an option that takes one of a few words.
type choice struct {
	value   string
	allowed []string
}

func (c *choice) String() string { return c.value }

// Type names the value in help.
func (c *choice) Type() string { return "{" + strings.Join(c.allowed, ",") + "}" }

// Set accepts an allowed word.
func (c *choice) Set(value string) error {
	for _, allowed := range c.allowed {
		if value == allowed {
			c.value = value
			return nil
		}
	}
	return &usageError{"invalid choice: " + pytext.Repr(value)}
}

func choiceFlag(cmd *cobra.Command, name, help string, allowed ...string) *choice {
	value := &choice{allowed: allowed}
	cmd.Flags().Var(value, name, help)
	return value
}

var (
	statuses   = []string{"open", "done", "cancelled"}
	priorities = []string{"low", "normal", "high"}
)

// given is the option's value, or nil when it was not given.
func given(cmd *cobra.Command, name string) *string {
	flag := cmd.Flags().Lookup(name)
	if flag == nil || !flag.Changed {
		return nil
	}
	value := flag.Value.String()
	return &value
}

// option is the option's value, "" when it was not given.
func option(cmd *cobra.Command, name string) string {
	if value := given(cmd, name); value != nil {
		return *value
	}
	return ""
}

func flagSet(cmd *cobra.Command, name string) bool {
	value, _ := cmd.Flags().GetBool(name)
	return value
}

func list(cmd *cobra.Command, name string) []string {
	values, _ := cmd.Flags().GetStringArray(name)
	return values
}

// integer is an argument that must be a number, as Python's int reads it.
func integer(text string) (int64, error) {
	cleaned := strings.ReplaceAll(pytext.Strip(text), "_", "")
	value, err := strconv.ParseInt(cleaned, 10, 64)
	if err != nil {
		return 0, &usageError{"invalid int value: " + pytext.Repr(text)}
	}
	return value, nil
}

// number is an integer option.
type number struct{ value int64 }

func (n *number) String() string { return strconv.FormatInt(n.value, 10) }

// Type names the value in help.
func (n *number) Type() string { return "int" }

// Set reads an integer.
func (n *number) Set(text string) error {
	value, err := integer(text)
	n.value = value
	return err
}

// oneline adds --oneline and its other name, --compact.
func oneline(cmd *cobra.Command, help string) {
	cmd.Flags().Bool("oneline", false, help)
	cmd.Flags().Bool("compact", false, help)
}

func isOneline(cmd *cobra.Command) bool { return flagSet(cmd, "oneline") || flagSet(cmd, "compact") }
