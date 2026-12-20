package denylist

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/pkg/compattest"
)

// The commands found in a command and the answer of the denylist are the
// desktop's, on the cases of the reference data; the oracle test compares
// the two on random commands and rules.
func TestReferenceDenylist(t *testing.T) {
	ref := compattest.Load(t)
	require.NotEmpty(t, ref.Denylist)
	for _, c := range ref.Denylist {
		found, ok := commands(c.Command)
		if c.ParsingFailed {
			// Found but not taken as parsed: only the answer counts.
			assert.False(t, ok, c.Command)
			assert.Equal(t, deref(c.Reason), Refusal(c.Command, c.Rules), "%q with rules %q", c.Command, c.Rules)
			continue
		}
		if stricter[c.Command] {
			// The desktop's grammar takes it apart; refused here instead.
			assert.False(t, ok, c.Command)
			assert.Equal(t, Unanalyzable, Refusal(c.Command, c.Rules), c.Command)
			continue
		}
		require.True(t, ok, c.Command)
		want := append([]string{}, c.Commands...)
		got := texts(found)
		slices.Sort(want)
		slices.Sort(got)
		assert.Equal(t, slices.Compact(want), slices.Compact(got), c.Command)
		// Name and arguments are split as the desktop splits them (1.11).
		for _, e := range c.Executables {
			assert.True(t, slices.ContainsFunc(found, func(s simple) bool {
				return s.name == e.Name && slices.Equal(s.args, e.Args)
			}), "%q: no command %q %q", c.Command, e.Name, e.Args)
		}
		reason := ""
		if c.Reason != nil {
			reason = *c.Reason
		}
		assert.Equal(t, reason, Refusal(c.Command, c.Rules), "%q with rules %q", c.Command, c.Rules)
	}
}

// stricter are reference commands the desktop's grammar reads with an error
// and takes apart, which grokbot-tunnel refuses instead (see commands), and
// one its bash parser does not accept: a variable as an end marker.
var stricter = map[string]bool{"[ a b ]": true, "[ a --b c ]": true, "cat <<$X\na\n$X": true}

// Lines that start with a backslash are fine in text and where they continue
// the line before, and so are the usual assignments.
func TestAnalyzable(t *testing.T) {
	for _, command := range []string{
		"\\rm x", "ls\n  \\rm x", "ls \\\n\\rm x", "sed 's/a/b/\n\\x'", "echo \"a\n\\b\"", "echo \"$x\n\\b\"", "cat <<EOF\na $(ls)\n\\b\nEOF",
		"cat <<'EOF'\na\n\\b\nEOF", "cat <<\\EOF\na\n\\b\nEOF", "a= ls", "a=; ls", "a=\nls", "a= > o; ls", "a=<(x); ls", "a=$x ls", "a=\\$ ls",
		"a=\"$\"; ls", "a=(1 2); ls", "a[b=c]=1; ls", "a=\\x ls", "while read a; do b; done <<< \"$(x)\"", "read a <<< $(x)",
	} {
		assert.Empty(t, Refusal(command, []string{"zz"}), command)
	}
}

// A command in a form the desktop's grammar reads in its own way, or that
// is not bash, is refused whatever the rules are; without rules it runs.
func TestUnanalyzable(t *testing.T) {
	for _, command := range []string{
		"echo (", "echo 'open", "[ -f x", "! { ls; }", "! for i in a; do ls; done", "time { ls; }", "coproc NAME { ls; }",
		"<<EOF cat\nbody\nEOF", "<<EOF\nbody\nEOF", "ls |& cat\necho next", "A=1 B=2\n! cat x", "A=1 B=2\n{ ls; }", "unset", "export",
		"unset A > out", "! A=1 ls", "", "unset A", "export A=1", "A=1",
		// Since 1.7: assignments the grammar misreads, lines that start with
		// a backslash, also where a here-string brings an error.
		"a=<x ls", "a=>x ls", "a=|ls", "a+=<x ls", "a[b=c]=<x; ls", "a=\\ ls; ls", "a=\\\nls; ls", "a=$ && ls", "a=x$\nls",
		"ls\n\\rm x", "ls \\\\\n\\rm x", "ls # c\\\n\\rm x", "ls $(a\n\\rm)", "cat <<EOF\n\\a\nEOF", "cat <<'\\E'\na\n\\E",
		"[[ -f x ]] <<< 'a\n\\b' && ls", "{ ls; } <<< $(x)", "x=1 <<< $(x)",
	} {
		assert.Equal(t, Unanalyzable, Refusal(command, []string{"zz"}), command)
		assert.Empty(t, Refusal(command, nil), command)
	}
	// The same forms where they are read.
	for _, command := range []string{
		"[ -f x ] && ls", "! ls", "! [ -f x ] && ls", "time ls", "coproc sleep 1", "cat <<EOF\nbody\nEOF", "ls |& cat", "A=1 B=2\nls",
		"A=1\n! cat x", "unset A; ls", "export A=1 && ls", "> out export A=1", "ls 2>&1 | cat\necho next",
	} {
		assert.Empty(t, Refusal(command, []string{"zz"}), command)
	}
}

// Several substitutions in backquotes are reported one by one; with only
// blanks between them the desktop's grammar reads them as one, which it does
// not take as parsed.
func TestBackquotes(t *testing.T) {
	found, ok := commands("echo `date` x `id -u`")
	require.True(t, ok)
	assert.Equal(t, []string{"echo `date` x `id -u`", "date", "id -u"}, texts(found))
	for _, command := range []string{"echo `a` `b`", "echo x`a`\t `b`", "echo \"`a` `b`\"", "x=`a` `b`", "echo `a` # x ` y", "echo \"`a`\" # `"} {
		_, ok := commands(command)
		assert.False(t, ok, command)
	}
}

// texts returns the commands as the desktop reports them.
func texts(found []simple) []string {
	out := make([]string, len(found))
	for i, c := range found {
		out[i] = c.text()
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// What the desktop's parser marks as not parsed since 1.4 is refused, though
// the commands in it are found; the same commands without the mark run.
func TestNotParsed(t *testing.T) {
	for _, command := range []string{
		"echo `a\\`b`", "echo `a\\b`", "echo $\\\n(x)", "echo $\\\r\n{x}", "cat <\\\n(x)",
		"test >&2 <<< str $(x)", "cat < in <<< s; echo `date`", "{ for i in a; do x; done }; echo $(y)", "{ (a) } && echo `b`", "{ cat; } > out <<< s && echo $'x'", "cat 2> /dev/null <<< s <(x)",
		strings.Repeat("a", maxCommandUnits+1), "cat <<EOF\n" + strings.Repeat("x", 1<<14+1) + "\nEOF",
	} {
		assert.Equal(t, Unanalyzable, Refusal(command, []string{"zz"}), "%.40q", command)
		assert.Empty(t, Refusal(command, nil), "%.40q", command)
	}
	for _, command := range []string{
		"echo `date`", "echo $(x)", "test >&2 <<< str", "cat <<< s > out; echo $(x)", "> out cat <<< s $(x)", "cat <<< a <<< b `c`",
		"cat >&2 <<< s \\` x", "{ for i in a; do x; done }", "{ for i in a; do x; done; }; echo $(y)", "{ for i in a; do x; done\n}; echo $(y)", "cat <<EOF <<< s\nb $(x)\nEOF", strings.Repeat("a", maxCommandUnits),
		"cat <<EOF\n" + strings.Repeat("x", 1<<14-1) + "\nEOF",
	} {
		assert.Empty(t, Refusal(command, []string{"zz"}), "%.40q", command)
	}
}

// A "[" test is read as the desktop's grammar reads it: what is not a test
// expression it takes for a command, which is not followed but refused.
func TestTestExpression(t *testing.T) {
	for _, words := range [][]string{
		{}, {"a"}, {"-z"}, {"!", "-f", "x"}, {"-f", "x", "-a", "-d", "y"}, {"a", "=", "b", "-o", "c", "=", "d"}, {"a", "-x", "b"},
		{"!", "a"}, {"$x"}, {"a", "=~", "b"}, {"1", "-lt", "2"},
		// Words that start with "-" but are not operators are operands.
		{"-f", "-1"}, {"-n", "--y"}, {"--y"}, {"-1", "=", "1"}, {"$x", "-eq", "-1"},
	} {
		assert.True(t, testExpression(words), "%q", words)
	}
	for _, words := range [][]string{
		{"a", "b"}, {"a", "="}, {"=", "a"}, {"-f", "x", "y"}, {"a", "=", "b", "c"}, {"!"}, {`\(`, "a", "=", "b", `\)`}, {"a", `\<`, "b"},
		// Operators the grammar reads with an error, taking "a --b c ]" for
		// a command.
		{"--force", "x"}, {"a", "--b", "c"}, {"-f1", "x"}, {"-f", "x", "-a", "--y", "z"},
	} {
		assert.False(t, testExpression(words), "%q", words)
	}
}
