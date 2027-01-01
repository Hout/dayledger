//go:build parity

package parity

// Days used below: 2026-12-28 is a Monday; Amsterdam springs forward on
// 2026-03-29 and falls back on 2026-10-25.

const tagged = "Took the #bus to work. #Café #straße #x-y a#no\n" +
	"TODO: Call the garage about the #car\n" +
	"- todo: Book MOT #Car due:fri prio:high\n" +
	"  TODO: indented is text\n" +
	"* TODO: Renew pass plan:tomorrow due:2w #bus"

var scenarios = []scenario{
	{name: "add-and-read", steps: []step{
		cmd("list"),
		cmd("add", tagged),
		{args: []string{"add"}, stdin: "piped line one\npiped line two\n"},
		cmd("add", "--text", "ΟΔΟΣ İstanbul 100% under_score back\\slash #ΟΔΟΣ"),
		cmd("add", "bell\a esc\x1b[31m bidi\u202e zero\u200bwidth zwj\u200d tab\t."),
		cmd("add", "crlf\r\nline\vvertical\fform\u2028sep"),
		cmd("list"),
		cmd("list", "--json"),
		cmd("list", "--oneline", "--limit", "2"),
		cmd("list", "--tag", "#car"),
		cmd("list", "--tag", "car", "--not-tag", "bus"),
		cmd("list", "--untagged"),
		cmd("list", "--date", "2026-12-28", "--limit", "0"),
		cmd("list", "--from", "2026-12-28", "--to", "2026-12-28"),
		cmd("search", "GARAGE"),
		cmd("search", "STRASSE"),
		cmd("search", "οδοσ"),
		cmd("search", "100%"),
		cmd("search", "_"),
		cmd("search", "\\"),
		cmd("tags"),
		cmd("todos"),
		cmd("todos", "--json"),
		cmd("todos", "--priority", "high"),
		cmd("todos", "--due-before", "2027-02-01", "--due-after", "2026-12-30"),
		cmd("todos", "--no-due"),
		cmd("todos", "--search", "bus"),
		cmd("todo", "find", "car"),
		cmd("entry", "show", "1"),
		cmd("entry", "show", "1", "--json"),
		cmd("export"),
		cmd("export", "--out", "out/export.md"),
	}},
	{name: "todo-lifecycle", steps: []step{
		cmd("add", "TODO: one\nTODO: two\nTODO: three #t"),
		cmd("todo", "show", "261228-1"),
		cmd("todo", "show", "261228-1", "--json"),
		cmd("todo", "show", "261228"),
		cmd("todo", "show", "999999-1"),
		cmd("todo", "edit", "261228-1", "--status", "done", "--note", "called"),
		cmd("todo", "edit", "261228-1", "--status", "done"),
		cmd("todo", "edit", "261228-1", "--status", "open"),
		cmd("todo", "edit", "261228-2", "--priority", "high", "--due", "2027-01-08", "--plan", "fri"),
		cmd("todo", "edit", "261228-2", "--due", "+1w", "--plan", "+1w"),
		cmd("todo", "edit", "261228-2", "--due", "two months"),
		cmd("todo", "edit", "261228-2", "--due", "auto", "--plan", "auto"),
		cmd("todo", "edit", "261228-2", "--due", "none", "--plan", "none"),
		cmd("todo", "edit", "261228-2", "--due", "2026-12-29", "--plan", "2026-12-31"),
		cmd("todo", "edit", "261228-3", "--text", "three changed #u"),
		cmd("todo", "edit", "261228-3", "--blocked", "waiting on #ops"),
		cmd("todos", "--blocked"),
		cmd("todos", "--blocked", "--json"),
		cmd("todo", "edit", "261228-3", "--unblock"),
		cmd("todo", "postpone", "261228-3"),
		cmd("todo", "postpone", "261228-3", "--to", "1w"),
		cmd("todo", "postpone", "261228-3", "--by", "3-workdays"),
		cmd("todo", "advance", "261228-3", "--by", "2d"),
		cmd("todo", "advance", "261228-3", "--by", "1y"),
		cmd("todo", "history", "261228-1"),
		cmd("todo", "history", "261228-3"),
		cmd("todo", "edit", "261228-1", "--status", "cancelled"),
		cmd("todos", "--completed"),
		cmd("todos", "--status", "cancelled"),
		cmd("todos", "--completed", "--from", "2026-12-28", "--to", "2026-12-28", "--json"),
		cmd("list"),
	}},
	{name: "status-lines", steps: []step{
		cmd("add", "TODO: alpha\nTODO: beta"),
		cmd("add", "BLOCKED[261228-1]: certificate\nTODO: ask, re 261228-1"),
		cmd("add", "BLOCKED[261228-2]"),
		cmd("add", "DONE[261228-2]: booked\nCANCEL[261228-1]"),
		cmd("add", "DONE[261228-9]"),
		cmd("add", "DONE[261228-3]\nclose[261228-3]"),
		cmd("todo", "show", "261228-1"),
		cmd("todo", "history", "261228-1"),
	}},
	{name: "explicit-ids-and-errors", steps: []step{
		cmd("add", "TODO[261228-5]: five\nTODO: six"),
		cmd("add", "TODO[261228-5]: again"),
		cmd("add", "TODO[261227-1]: wrong day"),
		cmd("add", "TODO[261228-1000000]: too big"),
		cmd("add", "TODO: due:fri"),
		cmd("add", "TODO: x due:fri due:mon"),
		cmd("add", "TODO: x prio:urgent"),
		cmd("add", "TODO: x due:soon"),
		cmd("add", "TODO: x due:+1w"),
		cmd("add", "TODO: x due: two months"),
		cmd("add", "TODO: x due:2026-12-30 plan:2026-12-31"),
		cmd("add", "   "),
		cmd("add", "a", "--text", "b"),
		cmd("add", "--at", "2026-03-29 02:30", "gap"),
		cmd("add", "--at", "2026-10-25 02:30", "fold"),
		cmd("add", "--at", "2026-12-28T09:15:00+05:00", "offset"),
		cmd("add", "--at", "2026-12-28T09:15:00Z", "zulu"),
		cmd("add", "--tz", "Asia/Tokyo", "--at", "2026-12-28 09:15", "tokyo"),
		cmd("add", "--tz", "Mars/Base", "nowhere"),
		cmd("add", "--at", "yesterday", "bad"),
		cmd("add", "--at", "0001-01-01 00:00", "early"),
		cmd("entry", "show", "99"),
		cmd("list", "--limit", "-1"),
		cmd("list", "--date", "28-12-2026"),
		cmd("list", "--json", "--oneline"),
		cmd("list", "--untagged", "--tag", "x"),
		cmd("todos", "--wrap"),
		cmd("todos", "--watch"),
		cmd("todos", "--from", "2026-12-28"),
		{args: []string{"nope"}, usage: true},
		{args: []string{"list", "--nope"}, usage: true},
		{args: []string{"todos", "--status", "bogus"}, usage: true},
		{args: []string{"entry", "show", "x"}, usage: true},
		{args: []string{}, usage: true},
		cmd("list", "--limit", "0"),
	}},
	{name: "entry-commands", steps: []step{
		cmd("add", "prose #a\nTODO: keep me\nTODO: second"),
		cmd("add", "plain"),
		cmd("entry", "edit", "1", "--text", "new prose #b"),
		cmd("entry", "edit", "1", "--text", "TODO: not allowed"),
		cmd("entry", "edit", "1", "--at", "2026-12-28T10:30:00+01:00"),
		cmd("entry", "edit", "1", "--at", "2026-12-29 10:30"),
		cmd("entry", "edit", "2", "--at", "2026-12-20 10:30", "--tz", "Asia/Tokyo"),
		cmd("entry", "edit", "2", "--tz", "Asia/Tokyo"),
		cmd("entry", "edit", "2"),
		{args: []string{"entry", "edit", "2", "--text", "-"}, stdin: "from stdin\n"},
		{args: []string{"entry", "edit", "1", "-e"}, editor: `printf 'TODO: third due:fri\n' >> "$1"`},
		{args: []string{"entry", "edit", "1", "-e"}, editor: `grep -v 'keep me' "$1" > "$1.n"; mv "$1.n" "$1"`},
		{args: []string{"add", "-e"}, editor: `printf 'from the editor #e\n' > "$1"`},
		{args: []string{"add", "-e"}, editor: `printf 'TODO: x prio:no\n' > "$1"`},
		{args: []string{"add", "-e"}, editor: `exit 3`},
		cmd("entry", "delete", "1"),
		cmd("entry", "delete", "1"),
		cmd("todos"),
		cmd("tags"),
		cmd("entry", "deleted"),
		cmd("entry", "deleted", "--json"),
		cmd("entry", "restore", "1"),
		cmd("entry", "restore", "1"),
	}},
	{name: "tag-rename", steps: []step{
		cmd("add", "a #bus and #BUS\nTODO: ride #bus"),
		cmd("add", "b #tram"),
		cmd("entry", "delete", "2"),
		cmd("tag", "rename", "bus", "tram", "--dry-run"),
		cmd("tag", "rename", "bus", "tram"),
		cmd("tag", "rename", "#bus", "#Tram", "--merge"),
		cmd("tag", "rename", "nothing", "x"),
		cmd("tag", "rename", "a b", "x"),
		cmd("todo", "history", "261228-1"),
		cmd("tags"),
	}},
	{name: "plan", steps: []step{
		{args: []string{"add", "TODO: a\nTODO: b prio:high\nTODO: c due:2026-12-30\nTODO: d prio:low\nTODO: e"},
			files: map[string]string{"data/config.toml": "[todos]\nmax_per_workday = 2\n" +
				"holidays = [\"01-01\", 2026-12-31]\n"}},
		cmd("add", "TODO: f\nTODO: g due:2026-12-30"),
		cmd("plan"),
		cmd("plan", "--keep", "261228-1"),
		cmd("plan", "--unfinished"),
		cmd("plan", "--apply"),
		{args: []string{"plan", "--unfinished", "--apply"}, now: "2026-12-30T17:00:00+01:00"},
		cmd("todos"),
	}},
	{name: "config-formats", steps: []step{
		{args: []string{"add", "--at", "28-12 09:15", "TODO: x due:05-01"},
			files: map[string]string{"data/config.toml": "[format]\ndate = \"%d-%m\"\n" +
				"datetime = \"%a %-d %b %H:%M\"\ntimezone = \"Europe/London\"\n" +
				"[todos]\ndefault_priority = \"low\"\ndefault_due_working_days = 3\n" +
				"done_entry = false\nworking_days = [\"sun\", \"Mon\", \"tue\"]\n"}},
		cmd("add", "today"),
		cmd("list"),
		cmd("list", "--date", "28-12"),
		cmd("list", "--date", "2026-12-28"),
		cmd("todos"),
		cmd("todo", "edit", "261228-1", "--due", "20-12"),
		cmd("todo", "edit", "261228-1", "--status", "done"),
		cmd("todo", "show", "261228-1"),
		cmd("export"),
	}},
	{name: "bad-config", steps: []step{
		{args: []string{"list"}, files: map[string]string{"c.toml": "[format]\ndate = \"%Z\"\n"}},
		{args: []string{"--config", "c.toml", "list"}},
		{args: []string{"--config", "w.toml", "list"},
			files: map[string]string{"w.toml": "[todos]\nworking_days = []\n"}},
		{args: []string{"--config", "n.toml", "list"},
			files: map[string]string{"n.toml": "[todos]\nmax_per_workday = -1\n"}},
		{args: []string{"--config", "h.toml", "list"},
			files: map[string]string{"h.toml": "[todos]\nholidays = [\"02-30\"]\n"}},
		{args: []string{"--config", "t.toml", "list"},
			files: map[string]string{"t.toml": "[format]\ntimezone = \"Nope/Where\"\n"}},
		{args: []string{"--config", "s.toml", "list"},
			files: map[string]string{"s.toml": "[format\n"}, loose: true},
		cmd("--config", "missing.toml", "list"),
	}},
	{name: "day", steps: []step{
		cmd("add", "--at", "2026-12-28 09:15", "Took the #bus.\nTODO: Call the garage #car"),
		{args: []string{"day"}, editor: `true`},
		{args: []string{"day"}, editor: `printf '\n## 14:30\nTODO: Book MOT due:fri\nDONE[261228-1]: booked\n' >> "$1"`},
		{args: []string{"day"}, editor: `printf 'headerless text\n\n' > "$1.n"; cat "$1" >> "$1.n"; mv "$1.n" "$1"`},
		{args: []string{"day"}, editor: `printf '\n## 25:00\nbad\n' >> "$1"`},
		{args: []string{"day"}, editor: `printf '# 2026-12-28\n' > "$1"`},
		{args: []string{"day", "2026-12-27"}, editor: `printf '\n## 08:00\nyesterday\n\\## 09:00\n' >> "$1"`},
		cmd("export"),
	}},
	{name: "backup", steps: []step{
		cmd("add", "x"),
		cmd("backup"),
		cmd("backup"),
		cmd("backup", "--force"),
		cmd("backup", "copy.db"),
		cmd("backup", "copy.db"),
		cmd("backup", "data/dayledger.db", "--force"),
		{args: []string{"backup", "note.txt", "--force"}, files: map[string]string{"note.txt": "text"}},
	}},
	{name: "trust", steps: []step{
		{args: []string{"list"}, files: map[string]string{"data/config.toml": ""}},
		cmd("trust"),
		cmd("list"),
		cmd("--dir", "elsewhere", "add", "x"),
		{args: []string{"list"}, env: []string{"DAYLEDGER_DIR=elsewhere"}},
		cmd("--dir", "none", "trust"),
	}},
	{name: "dash-text-and-options", steps: []step{
		cmd("add", "- TODO: bulleted due:fri"),
		cmd("add", "* TODO: starred"),
		cmd("add", "-leading words"),
		cmd("add", "--text", "- TODO: via option"),
		cmd("add", "--", "-x"),
		cmd("todo", "edit", "261228-1", "--note", "- a note"),
		cmd("todo", "edit", "261228-1", "--text", "- dashed text"),
		cmd("search", "- TODO"),
		cmd("todo", "find", "- dashed"),
		cmd("list", "--limit=2"),
		cmd("list", "--compact"),
		{args: []string{"list", "--dir", "data"}, usage: true},
		{args: []string{"add", "a", "b"}, usage: true},
		{args: []string{"todo"}, usage: true},
		{args: []string{"tag", "nope"}, usage: true},
		{args: []string{"todo", "advance", "261228-1"}, usage: true},
		{args: []string{"todo", "edit", "261228-1", "--blocked", "x", "--unblock"}, usage: true},
		{args: []string{"todo", "postpone", "261228-1", "--to", "fri", "--by", "1w"}, usage: true},
		cmd("todo", "edit", "261228-1", "--due", ""),
		cmd("todo", "edit", "261228-1", "--text", ""),
		cmd("add", "--text", ""),
		cmd("add", "--at", "", "no time"),
		cmd("add", "bad\xffbyte"),
		cmd("tag", "rename", "\xff", "a"),
		cmd("--dir=data", "tags"),
		cmd("plan", "--keep", "nope"),
	}},
	{name: "migrate-v1", sql: "../store/testdata/v1.sql", steps: []step{
		cmd("list"), cmd("todos"), cmd("todo", "history", "261228-1"),
		cmd("todo", "edit", "261228-1", "--plan", "fri", "--blocked", "x"),
	}},
	{name: "migrate-v2", sql: "../store/testdata/v2.sql", steps: []step{
		cmd("export"), cmd("todo", "show", "261228-1"), cmd("add", "DONE[261228-1]: ok"),
	}},
	{name: "day-conflicts", steps: []step{
		cmd("add", "--at", "2026-12-28 09:15", "one\nTODO: call due:fri"),
		cmd("add", "--at", "2026-12-28 10:00", "two"),
		{args: []string{"day"}, editor: changeElsewhere + `sed 's/^one$/mine/' "$1" > "$1.n"; mv "$1.n" "$1"`},
		{args: []string{"day"}, editor: `sed 's/due:[0-9-]*/due:2027-01-08 prio:high/' "$1" > "$1.n"; mv "$1.n" "$1"`},
		{args: []string{"day"}, editor: `grep -v 'TODO\[' "$1" > "$1.n"; mv "$1.n" "$1"`},
		{args: []string{"day"}, editor: `sed 's/## 10:00/## 11:30/' "$1" > "$1.n"; mv "$1.n" "$1"`},
		{args: []string{"day"}, editor: `printf 'garbage\n## 09:\n## #7\n' >> "$1"`},
		{args: []string{"day"}, editor: `printf '\n## 16:00\n  TODO: indented\nDONE[261228-9]\n' >> "$1"`},
		{args: []string{"day"}, editor: `printf '\n## 16:00\n  TODO: indented\n' >> "$1"`},
		cmd("day", "--editor-cmd", "no-such-editor-here"),
		cmd("day", "--editor-cmd", "false"),
		cmd("day", "--editor-cmd", "'unclosed"),
		cmd("day", "--live", "--editor-cmd", "vim"),
		cmd("day", "not-a-date"),
		cmd("export"),
	}},
	{name: "repeated-tokens", steps: []step{
		cmd("add", "--at", "2026-12-28 09:15", "TODO: a\nTODO: b"),
		cmd("todo", "edit", "261228-1", "--text", "a due:fri due:mon"),
		{args: []string{"day"}, editor: `true`},
		{args: []string{"day"}, editor: `printf '\n## 14:30\nmore\n' >> "$1"`},
		{args: []string{"entry", "edit", "1", "-e"}, editor: `sed 's/: b/: c/' "$1" > "$1.n"; mv "$1.n" "$1"`},
		{args: []string{"entry", "edit", "1", "-e"}, editor: `sed 's/: a/: z/' "$1" > "$1.n"; mv "$1.n" "$1"`},
		{args: []string{"add", "TODO: x due:fri due:mon"}},
		cmd("export"),
	}},
	{name: "live-saves", steps: []step{
		cmd("add", "--at", "2026-12-28 09:15", "one\nTODO: call due:2026-12-28"),
		cmd("add", "TODO: late"),
		cmd("todo", "edit", "261228-2", "--blocked", "parts"),
		{args: []string{"day", "--live"}, editor: `sleep 0.6
printf '\n## 13:00\nadded live\nTODO: new one\n' >> "$1"
sleep 0.8
cp "$1" "$HOME/after-first-save"
"$DAYLEDGER_BIN" --dir data add 'from outside' >/dev/null
sleep 1
cp "$1" "$HOME/after-outside-change"
printf 'more\n' >> "$1"
sleep 0.8
cp "$1" "$HOME/at-end"
`},
		cmd("export"),
	}},
	{name: "live-stale-save", steps: []step{
		cmd("add", "--at", "2026-12-28 09:15", "one"),
		{args: []string{"day", "--live"}, editor: `sleep 0.6
cp "$1" "$HOME/loaded"
"$DAYLEDGER_BIN" --dir data add 'from outside' >/dev/null
sleep 1
cp "$HOME/loaded" "$1"
printf '\n## 13:00\ntyped in a stale tab\n' >> "$1"
sleep 1
cp "$1" "$HOME/after-stale-save"
printf 'again\n' >> "$1"
sleep 1
`},
		cmd("export"),
	}},
	{name: "live-marker-and-leftover", steps: []step{
		cmd("add", "--at", "2026-12-28 09:15", "one"),
		cmd("add", "--at", "2026-12-28 10:15", "two"),
		{args: []string{"day", "--live"}, editor: `sleep 0.6
"$DAYLEDGER_BIN" --dir data add 'from outside' >/dev/null
sleep 1
sed '1d' "$1" > "$1.n"; printf 'typed\n' >> "$1.n"; mv "$1.n" "$1"
sleep 0.8
`},
		{args: []string{"day", "--live"}, editor: `true`},
		cmd("day", "2026-12-29", "--live", "--editor-cmd", "true"),
		cmd("export"),
	}},
	{name: "live-mistakes", steps: []step{
		cmd("add", "--at", "2026-12-28 09:15", "one\nTODO: keep"),
		{args: []string{"day", "--live"}, editor: `sleep 0.6
printf '\n## 25:00\nbad\n' >> "$1"
sleep 0.8
grep -v -e '25:00' -e '^bad' "$1" > "$1.n"; mv "$1.n" "$1"
sleep 0.8
grep -v 'TODO' "$1" > "$1.n"; mv "$1.n" "$1"
sleep 0.8
`},
		{args: []string{"day", "--live", "2026-12-28"}, editor: `true`},
		{args: []string{"day", "--live", "2026-12-20"}, editor: `printf '\n## 08:00\npast\n' >> "$1"`},
		{args: []string{"day", "--live"}, editor: `rm "$1"`},
		cmd("day", "--live", "--editor-cmd", "no-such-editor-here"),
	}},
}

// changeElsewhere edits the journal while the editor has the day text open.
const changeElsewhere = `"$DAYLEDGER_BIN" --dir data entry edit 2 --text 'changed by another' >/dev/null
`
