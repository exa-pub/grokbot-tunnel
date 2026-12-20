package denylist

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"mvdan.cc/sh/v3/syntax"
)

// commands returns the simple commands in command as the desktop's parser
// reports them: the name and the arguments of each, as written. ok is false if the command does not parse or has a form
// that the grammar the desktop uses is known to read in its own way and
// that is not followed here; such a command is refused.
//
// That grammar is not bash's. Where the two differ on commands that mean
// something, the desktop's reading is followed:
//
//   - "time", "coproc" and "let" are commands, and what follows them, an
//     assignment included, their arguments;
//   - "unset", "unsetenv" and the declaration builtins (declare, typeset,
//     export, readonly, local) are not commands, unless they follow "!", an
//     assignment or a redirection; "[ … ]" is not one either. What is
//     substituted in their arguments is looked at all the same;
//   - a word after a redirection of a command belongs to the redirection,
//     not to the command's arguments, except after a here-string.
//
// What is substituted in backquotes inside a here-document the desktop does
// not look at; grokbot-tunnel does.
//
// Forms that the grammar is known to take apart are not followed but
// refused: a "[" that is not closed or does not hold a test expression
// (testExpression), a "!" before anything but a simple
// command, a declaration, a test or a subshell, "time" and "coproc" before
// a compound command, a here-document before its command or without one, a
// line break after a "|&" pipeline, a line of several assignments before a
// line that does not start with a simple command, and "unset" or a
// declaration builtin without arguments or with a redirection after it.
//
// Since 1.4 the desktop also refuses what its parser marks as not parsed
// (u6t's parsingFailed) though it found the commands; so does this:
// a substitution in backquotes that holds a backslash or another backquote,
// two of them with only blanks between, which the grammar reads as one, a
// substitution or process substitution broken by line continuations, a
// command too long or with too costly here-documents for the parser's
// budget, and a command its grammar reads with an error that holds a
// substitution. The errors followed are a here-string after a redirection
// to a file or after something that takes none (hereStringMisplaced), and a
// group whose last command ends right before its "}".
//
// Since 1.7 it also refuses a line that starts with a backslash, unless the
// line is text in quotes or in a here-document or continues the line before:
// the grammar takes the first word of such a line for an argument of the
// command before it, so that a rule would not see "\rm" there. So it does an
// assignment that the grammar reads with an error (misreadValue).
//
// Since 1.14 it also refuses a here-document that its grammar may end
// elsewhere than bash does (heredocMisread).
func commands(command string) (found []simple, ok bool) {
	if overBudget(command) || continuedSubstitution.MatchString(command) {
		return nil, false
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash), syntax.KeepComments(true)).Parse(strings.NewReader(command), "")
	if err != nil {
		return nil, false
	}
	w := walker{source: command, wrapped: map[*syntax.Stmt]bool{}, negated: map[*syntax.Stmt]bool{}}
	syntax.Walk(file, w.visit)
	if w.grammarError && substitutionMark.MatchString(command) || w.adjacentBackquotes() || w.backslashLine() {
		return nil, false
	}
	return w.found, !w.unknown
}

var (
	// substitutionMark is the desktop's Jy: a backquote, "$(", "$'", "<("
	// or ">(" that no backslash escapes. It looks at the text alone, quotes
	// included.
	substitutionMark = regexp.MustCompile("^(?:[^\\\\]|\\\\(?s:.))*?(?:`|\\$[(']|[<>]\\()")
	// continuedSubstitution is the desktop's t6t: "$(", "${", "$'", "<(" or
	// ">(" with line continuations inside the marker.
	continuedSubstitution = regexp.MustCompile(`\$(?:\\\r?\n)+[({']|[<>](?:\\\r?\n)+\(`)
	// plainBackquotes is the only substitution in backquotes the desktop
	// takes as parsed: without a backslash or another backquote inside.
	plainBackquotes = regexp.MustCompile("^`[^`\\\\]*`$")
)

// The desktop parser's budget (o6t): the length of a command, in UTF-16
// code units, and the cost of its here-documents.
const (
	maxCommandUnits = 256 * 1024
	maxHeredocCost  = 1 << 28
)

// overBudget reports whether the desktop's parser cuts command short and
// so does not take it as parsed: when it is longer than maxCommandUnits, or
// when, from the line of its first "<<" on, the squares of the lengths of
// its lines add up to more than maxHeredocCost (i6t). Lengths are counted
// in UTF-16 code units, as JavaScript does. The parser's time budget of a
// second is not followed.
func overBudget(command string) bool {
	units := utf16.Encode([]rune(command))
	if len(units) > maxCommandUnits {
		return true
	}
	first := strings.Index(command, "<<")
	if first < 0 {
		return false
	}
	start := strings.LastIndexByte(command[:first], '\n') + 1
	cost := 0.0
	for _, line := range strings.Split(command[start:], "\n") {
		n := float64(len(utf16.Encode([]rune(line))))
		if cost += n * n; cost > maxHeredocCost {
			return true
		}
	}
	return false
}

// hereStringError reports a here-string of st that the desktop's grammar
// reads with an error.
func (w *walker) hereStringError(st *syntax.Stmt) bool {
	return w.hereStringAfterFile(st) || hereStringMisplaced(st)
}

// hereStringAfterFile reports whether a here-string of st follows a
// redirection to or from a file after its command, which the desktop's
// grammar does not read without an error. Redirections before a simple
// command's name and here-documents do not count; the command of a
// statement that "time" or "coproc" runs is that word.
func (w *walker) hereStringAfterFile(st *syntax.Stmt) bool {
	start := uint(0)
	if call, ok := st.Cmd.(*syntax.CallExpr); ok && len(call.Args) > 0 && !w.wrapped[st] {
		start = call.Args[0].Pos().Offset()
	}
	redirs := append([]*syntax.Redirect(nil), st.Redirs...)
	slices.SortFunc(redirs, func(a, b *syntax.Redirect) int { return cmp.Compare(a.Pos().Offset(), b.Pos().Offset()) })
	file := false
	for _, r := range redirs {
		switch {
		case r.Op == syntax.WordHdoc:
			if file {
				return true
			}
		case r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc:
		case r.Pos().Offset() > start:
			file = true
		}
	}
	return false
}

// hereStringMisplaced reports whether st has a here-string but no command
// the desktop's grammar knows one after: it does after a simple command, "if"
// and "while", not after a test, a group or assignments alone. In a pipeline
// it loses a command with an assignment and a redirection before its name.
func hereStringMisplaced(st *syntax.Stmt) bool {
	if !slices.ContainsFunc(st.Redirs, func(r *syntax.Redirect) bool { return r.Op == syntax.WordHdoc }) {
		return false
	}
	switch cmd := st.Cmd.(type) {
	case *syntax.CallExpr:
		return len(cmd.Args) == 0 || len(cmd.Assigns) > 0 && redirected(st, cmd.Args[0].Pos().Offset())
	case nil, *syntax.IfClause, *syntax.WhileClause, *syntax.TimeClause, *syntax.CoprocClause, *syntax.LetClause:
		return false
	}
	return true
}

type walker struct {
	source string
	found  []simple
	// wrapped are the statements whose command "time" or "coproc" runs:
	// they are reported with it.
	wrapped map[*syntax.Stmt]bool
	// negated are the statements a "!" stands before: the first of a
	// pipeline or list, to the desktop's grammar.
	negated map[*syntax.Stmt]bool
	// assigned is the last statement of two or more assignments and
	// nothing else, until the statement after it is seen.
	assigned *syntax.Stmt
	// unknown is set by a form whose reading by the desktop is not known.
	unknown bool
	// grammarError is set by a form the desktop's grammar reads with an
	// error but still finds the commands of.
	grammarError bool
	// quoted are the substitutions in backquotes, in the order they start.
	quoted []*syntax.CmdSubst
	// comments are the comments of the command.
	comments []*syntax.Comment
	// texts are the parts of the command that are literal text: in quotes,
	// without what is expanded there, and in here-documents.
	texts []span
}

// span is a part of the command, from its first byte to the one after its
// last.
type span struct{ start, end uint }

func spanOf(n syntax.Node) span { return span{n.Pos().Offset(), n.End().Offset()} }

func within(spans []span, at uint) bool {
	return slices.ContainsFunc(spans, func(s span) bool { return s.start <= at && at < s.end })
}

// detail looks at the parts of commands that matter since 1.7: it notes what
// is literal text in a quoted text or a here-document, and whether an
// assignment has a form the desktop's grammar misreads.
func (w *walker) detail(n syntax.Node) {
	var parts []syntax.WordPart
	switch x := n.(type) {
	case *syntax.Assign:
		w.unknown = w.unknown || w.misreadValue(x)
	case *syntax.SglQuoted:
		w.texts = append(w.texts, spanOf(x))
	case *syntax.DblQuoted:
		parts = x.Parts
	case *syntax.Redirect:
		if x.Hdoc != nil {
			parts = x.Hdoc.Parts
			// The line of the end marker is not text.
			w.unknown = w.unknown || backslashMarker.MatchString(w.text(x.Word))
		}
		if x.Op == syntax.Hdoc || x.Op == syntax.DashHdoc {
			w.unknown = w.unknown || w.heredocMisread(x)
		}
	}
	for _, part := range parts {
		if lit, ok := part.(*syntax.Lit); ok {
			w.texts = append(w.texts, spanOf(lit))
		}
	}
}

// misreadValue reports an assignment whose value the desktop's grammar reads
// with an error, at least before some commands, which the desktop refuses
// since 1.7 ($_t): one without a value right before a redirection or a pipe,
// one whose value starts with an escaped blank or line break, or one that
// ends in a bare "$".
func (w *walker) misreadValue(x *syntax.Assign) bool {
	if x.Naked || x.Array != nil {
		return false
	}
	if x.Value != nil && len(x.Value.Parts) > 0 {
		last, ok := x.Value.Parts[len(x.Value.Parts)-1].(*syntax.Lit)
		if ok && strings.HasSuffix(last.Value, "$") && !strings.HasSuffix(last.Value, `\$`) {
			return true
		}
	}
	left := x.Name.End().Offset()
	if x.Index != nil {
		left = x.Index.End().Offset() // it may hold a "=" too
	}
	_, value, _ := strings.Cut(w.source[left:], "=")
	if x.Value == nil && value != "" && strings.ContainsRune("<>|", rune(value[0])) {
		return true
	}
	return escapedBlank.MatchString(value)
}

var (
	// escapedBlank matches a value that starts with an escaped blank or line
	// break.
	escapedBlank = regexp.MustCompile(`^\\[ \t\r\n]`)
	// backslashMarker matches the word after "<<" of a here-document whose
	// end marker starts with a backslash.
	backslashMarker = regexp.MustCompile(`^(\$?['"]\\|\\\\)`)
)

// backslashLine reports a line that starts with a backslash and is neither
// literal text nor the continuation of the line before (the desktop's U_t).
// If the desktop's grammar reads the command with an error, any line that
// starts with a backslash counts.
func (w *walker) backslashLine() bool {
	for i := range len(w.source) - 1 {
		if w.source[i] != '\n' || w.source[i+1] != '\\' {
			continue
		}
		at := uint(i) //nolint:gosec // an index
		if w.grammarError {
			return true
		}
		if within(w.texts, at) {
			continue
		}
		before := w.source[:i]
		escaped := (len(before)-len(strings.TrimRight(before, `\`)))%2 == 1
		if !escaped || slices.ContainsFunc(w.comments, func(c *syntax.Comment) bool {
			return within([]span{spanOf(c)}, at-1)
		}) {
			return true
		}
	}
	return false
}

// blankLines matches what separates two statements on lines of their own.
var blankLines = regexp.MustCompile(`^[ \t]*(#[^\n]*)?(\n[ \t]*(#[^\n]*)?)+$`)

func (w *walker) text(n syntax.Node) string { return w.source[n.Pos().Offset():n.End().Offset()] }

// simple is a simple command as the desktop's parser reports it: its name
// and its arguments, as written.
type simple struct {
	name string
	args []string
}

// text is the command as the desktop reports it, its words joined by single
// spaces (its fullText).
func (c simple) text() string { return strings.Join(append([]string{c.name}, c.args...), " ") }

func (w *walker) add(words []string) {
	w.found = append(w.found, simple{name: words[0], args: slices.Clone(words[1:])})
}

func (w *walker) visit(n syntax.Node) bool {
	w.detail(n)
	switch x := n.(type) {
	case *syntax.BinaryCmd:
		if x.Op == syntax.PipeAll && strings.Contains(w.source[x.OpPos.Offset():], "\n") {
			// After "|&" the desktop's grammar does not end a command at
			// the end of its line.
			w.unknown = true
		}
	case *syntax.Stmt:
		w.afterAssignments(x)
		if x.Negated {
			w.negation(first(x))
		}
		w.grammarError = w.grammarError || w.hereStringError(x)
		w.statement(x)
	case *syntax.Block:
		// A group whose last command ends without ";" or a line break
		// before "}", as a compound command may.
		if n := len(x.Stmts); n > 0 {
			last := x.Stmts[n-1]
			gap := w.source[min(last.End().Offset(), x.Rbrace.Offset()):x.Rbrace.Offset()]
			w.grammarError = w.grammarError || !last.Semicolon.IsValid() && !strings.Contains(gap, "\n")
		}
	case *syntax.Comment:
		w.comments = append(w.comments, x)
	case *syntax.CmdSubst:
		if x.Backquotes {
			w.quoted = append(w.quoted, x)
			w.unknown = w.unknown || !plainBackquotes.MatchString(w.text(x))
		}
	}
	return true
}

// adjacentBackquotes reports two substitutions in backquotes with nothing
// but blanks between them, which the desktop's grammar takes for one
// holding backquotes, and a substitution in backquotes followed on its line
// by a comment with an odd number of backquotes, which it reads with an
// error.
func (w *walker) adjacentBackquotes() bool {
	for _, c := range w.comments {
		if strings.Count(c.Text, "`")%2 == 0 {
			continue
		}
		for _, q := range w.quoted {
			if q.Right.Line() == c.Hash.Line() && q.Right.Offset() < c.Hash.Offset() {
				return true
			}
		}
	}
	quoted := slices.Clone(w.quoted)
	slices.SortFunc(quoted, func(a, b *syntax.CmdSubst) int { return cmp.Compare(a.Pos().Offset(), b.Pos().Offset()) })
	for i := 1; i < len(quoted); i++ {
		end, start := quoted[i-1].End().Offset(), quoted[i].Pos().Offset()
		if end <= start && strings.Trim(w.source[end:start], " \t") == "" {
			return true
		}
	}
	return false
}

// statement reports the command of st, if it is one to the desktop.
func (w *walker) statement(st *syntax.Stmt) {
	switch cmd := st.Cmd.(type) {
	case nil:
		// Only redirections. A here-document without a command is read as
		// commands by the desktop.
		w.unknown = w.unknown || hasHeredoc(st.Redirs)
	case *syntax.CallExpr:
		if !w.wrapped[st] {
			w.call(st, cmd)
		}
	case *syntax.DeclClause:
		w.declaration(st, cmd)
	case *syntax.TimeClause:
		prefix := []string{"time"}
		if cmd.PosixFormat {
			prefix = append(prefix, "-p")
		}
		w.wrapper(st, prefix, cmd.Stmt)
	case *syntax.CoprocClause:
		if cmd.Name != nil {
			w.unknown = true // a named coprocess runs a compound command
		}
		w.wrapper(st, []string{"coproc"}, cmd.Stmt)
	case *syntax.LetClause:
		words := make([]string, 1, 1+len(cmd.Exprs))
		words[0] = "let"
		for _, expr := range cmd.Exprs {
			words = append(words, w.text(expr))
		}
		w.add(words)
	}
}

// afterAssignments looks at st, the statement seen after a line of several
// assignments: unless it starts with a simple command on the next line, the
// desktop's grammar takes the assignments for the start of it.
func (w *walker) afterAssignments(st *syntax.Stmt) {
	if before := w.assigned; before != nil {
		w.assigned = nil
		if end, start := before.End().Offset(), st.Pos().Offset(); end <= start && blankLines.MatchString(w.source[end:start]) {
			lead := first(st)
			call, simple := lead.Cmd.(*syntax.CallExpr)
			w.unknown = w.unknown || !simple || len(call.Args) == 0 || st.Negated || lead.Negated
		}
	}
	if call, ok := st.Cmd.(*syntax.CallExpr); ok && len(call.Args) == 0 && len(call.Assigns) > 1 {
		w.assigned = st
	}
}

// first returns the statement st starts with: itself, or the first of its
// pipeline or list.
func first(st *syntax.Stmt) *syntax.Stmt {
	for {
		binary, ok := st.Cmd.(*syntax.BinaryCmd)
		if !ok {
			return st
		}
		st = binary.X
	}
}

// negation notes that a "!" stands before st. The desktop's grammar knows
// it before a simple command, a declaration, a test and a subshell; before
// anything else it reads keywords as commands.
func (w *walker) negation(st *syntax.Stmt) {
	w.negated[st] = true
	known := false
	switch cmd := st.Cmd.(type) {
	case *syntax.CallExpr:
		known = len(cmd.Assigns) == 0 && len(cmd.Args) > 0 && !redirected(st, cmd.Args[0].Pos().Offset())
	case *syntax.DeclClause:
		known = !redirected(st, cmd.Pos().Offset())
	case *syntax.TestClause, *syntax.Subshell:
		known = true
	}
	w.unknown = w.unknown || !known
}

// redirected reports whether a redirection of st precedes offset start.
func redirected(st *syntax.Stmt, start uint) bool {
	for _, r := range st.Redirs {
		if r.Pos().Offset() < start {
			return true
		}
	}
	return false
}

func hasHeredoc(redirs []*syntax.Redirect) bool {
	for _, r := range redirs {
		if r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc {
			return true
		}
	}
	return false
}

// limit returns the offset of the first redirection of st at or after from
// that ends the arguments of its command, and whether there is one.
func limit(st *syntax.Stmt, from uint) (uint, bool) {
	at, found := uint(0), false
	for _, r := range st.Redirs {
		if pos := r.Pos().Offset(); r.Op != syntax.WordHdoc && pos >= from && (!found || pos < at) {
			at, found = pos, true
		}
	}
	return at, found
}

// plain reports whether nothing precedes the command of st, which starts at
// offset start: no "!" and no redirection.
func (w *walker) plain(st *syntax.Stmt, start uint) bool {
	return !w.negated[st] && !redirected(st, start)
}

// words returns the words of nodes that precede the first redirection of
// st after from.
func words[N syntax.Node](w *walker, st *syntax.Stmt, from uint, nodes []N) []string {
	end, limited := limit(st, from)
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if limited && n.Pos().Offset() >= end {
			break
		}
		out = append(out, w.text(n))
	}
	return out
}

func (w *walker) call(st *syntax.Stmt, call *syntax.CallExpr) {
	if len(call.Args) == 0 {
		return // only assignments
	}
	name := call.Args[0]
	start := name.Pos().Offset()
	if hasHeredoc(st.Redirs) && redirected(st, start) {
		w.unknown = true // a here-document before the command
		return
	}
	switch w.text(name) {
	case "[":
		w.test(st, call)
		return
	case "unset", "unsetenv":
		if len(call.Args) == 1 || len(st.Redirs) > 0 && !redirected(st, start) {
			w.unknown = true // without a name or redirected, the grammar loses what follows
			return
		}
		if len(call.Assigns) == 0 && w.plain(st, start) {
			return
		}
	}
	w.add(words(w, st, name.End().Offset(), call.Args))
}

// test looks at a "[" test: not a command when it is closed and holds a
// test expression. Any other use the desktop's grammar takes apart.
func (w *walker) test(st *syntax.Stmt, call *syntax.CallExpr) {
	args := call.Args[1:]
	if len(call.Assigns) > 0 || len(st.Redirs) > 0 || len(args) == 0 || w.text(args[len(args)-1]) != "]" {
		w.unknown = true
		return
	}
	words := make([]string, len(args)-1)
	for i, word := range args[:len(args)-1] {
		words[i] = w.text(word)
	}
	w.unknown = w.unknown || !testExpression(words)
}

// testExpression reports whether the words between "[" and "]" form an
// expression the desktop's grammar reads: nothing, or terms joined by
// binary operators. Anything else it reads with an error, taking the words
// for a command.
func testExpression(words []string) bool {
	if len(words) == 0 {
		return true
	}
	i := testTerm(words, 0)
	for i >= 0 && i < len(words) {
		if !binaryOperator(words[i]) {
			return false
		}
		i = testTerm(words, i+1)
	}
	return i == len(words)
}

// testTerm returns where the term of a test expression that starts at i
// ends, or -1 if there is none: "!" and a term, a unary operator and a word,
// or a word.
func testTerm(words []string, i int) int {
	switch {
	case i >= len(words):
		return -1
	case words[i] == "!":
		return testTerm(words, i+1)
	case unaryOperator(words[i]) && i+1 < len(words) && !binaryOperator(words[i+1]) && words[i+1] != "!":
		return i + 2
	default:
		return i + 1
	}
}

// unaryOperator reports a word of the form of the grammar's test operators:
// "-" and ASCII letters. Another word that starts with "-", such as
// "--force" or "-1", it reads as an operand, and as an operator with an
// error.
var unaryOperator = regexp.MustCompile(`^-[A-Za-z]+$`).MatchString

// binaryOperator reports a test operator or one of "=", "==", "!=" and
// "=~".
func binaryOperator(s string) bool {
	return unaryOperator(s) || s == "=" || s == "==" || s == "!=" || s == "=~"
}

// declaration reports a declaration builtin as a command where the
// desktop's grammar does: after "!" or a redirection.
func (w *walker) declaration(st *syntax.Stmt, decl *syntax.DeclClause) {
	if len(decl.Args) == 0 || len(st.Redirs) > 0 && !redirected(st, decl.Pos().Offset()) {
		w.unknown = true // as for "unset"
		return
	}
	if w.plain(st, decl.Pos().Offset()) {
		return
	}
	w.add(append([]string{decl.Variant.Value}, words(w, st, decl.Variant.End().Offset(), decl.Args)...))
}

// wrapper reports "time" or "coproc", in prefix, with the simple command
// that inner starts with as its arguments.
func (w *walker) wrapper(st *syntax.Stmt, prefix []string, inner *syntax.Stmt) {
	if inner == nil || inner.Cmd == nil {
		w.add(prefix)
		return
	}
	first := first(inner)
	call, ok := first.Cmd.(*syntax.CallExpr)
	if !ok || first.Negated || inner.Negated || !w.plain(st, st.Cmd.Pos().Offset()) {
		w.unknown = true
		return
	}
	w.wrapped[first] = true
	// Assignments and arguments, in the order they are written.
	nodes := make([]syntax.Node, 0, len(call.Assigns)+len(call.Args))
	for _, a := range call.Assigns {
		nodes = append(nodes, a)
	}
	for _, a := range call.Args {
		nodes = append(nodes, a)
	}
	w.add(append(prefix, words(w, first, st.Cmd.Pos().Offset(), nodes)...))
}
