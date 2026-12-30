package manifest

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// EditProject returns the settings file data changed to declare desired. The
// file is the operator's: only the lines that differ are touched, and data
// itself is returned when it already declares desired. A change that cannot be
// made that way is an error.
func EditProject(data []byte, desired Project) ([]byte, error) {
	current, err := ParseProject(data)
	if err != nil {
		return nil, err
	}
	have, before, err := projectTree(current)
	if err != nil {
		return nil, err
	}
	want, after, err := projectTree(desired)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(have, want) {
		return data, nil
	}
	if _, err := ParseProject(want); err != nil {
		return nil, err
	}

	e := editor{data: slices.Clone(data), eol: "\n"}
	if bytes.Contains(data, []byte("\r\n")) {
		e.eol = "\r\n"
	}
	// Edits work on whole lines. A missing final newline is restored below.
	unterminated := !bytes.HasSuffix(data, []byte("\n"))
	if unterminated {
		e.data = append(e.data, e.eol...)
	}
	err = e.apply(nil, before, after)
	if err == nil && unterminated {
		e.data = bytes.TrimSuffix(e.data, []byte(e.eol))
	}
	if err == nil {
		err = declares(e.data, want)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot change only the affected lines of the settings file, so it is left as it was; make the change by hand: %w", err)
	}
	return e.data, nil
}

// projectTree returns the canonical form of a project and the same as a tree.
func projectTree(project Project) ([]byte, map[string]any, error) {
	data, err := toml.Marshal(project)
	if err != nil {
		return nil, nil, err
	}
	var tree map[string]any
	err = toml.Unmarshal(data, &tree)
	return data, tree, err
}

// declares checks that an edited file means exactly what was intended.
func declares(data, want []byte) error {
	project, err := ParseProject(data)
	if err != nil {
		return err
	}
	got, _, err := projectTree(project)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return errors.New("the edited file would not declare the intended settings")
	}
	return nil
}

type editor struct {
	data  []byte
	eol   string
	quote byte // of the strings the file already holds
	exprs []expression
	items []item
}

// expression is a table header or a top-level key with its value.
type expression struct {
	header     bool
	path       []string // of the table or key
	start, end int      // the lines it occupies, with the final newline
	keys       string   // a header's key as written
}

// item is a key and its value, at the top level or in an inline table.
type item struct {
	path       []string
	expr       int // the expression that holds it
	parent     int // the item whose inline table holds it, or -1
	start      int // of the key
	value, end int // of the value
	kind       unstable.Kind
	elements   [][2]int // of an array; -1 where the parser gives no position
}

// parse reads the positions of the current document. Every edit moves them.
func (e *editor) parse() error {
	e.exprs, e.items = nil, nil
	var parser unstable.Parser
	parser.Reset(e.data)
	var section []string
	basic, literal := 0, 0
	count := func(raw unstable.Range) {
		switch {
		case raw.Length == 0:
		case e.data[raw.Offset] == '"':
			basic++
		case e.data[raw.Offset] == '\'':
			literal++
		}
	}
	keys := func(node *unstable.Node) (path []string, from, to int) {
		from = -1
		for it := node.Key(); it.Next(); {
			part := it.Node()
			count(part.Raw)
			path = append(path, string(part.Data))
			if from < 0 {
				from = int(part.Raw.Offset)
			}
			to = int(part.Raw.Offset + part.Raw.Length)
		}
		return path, from, to
	}
	var keyValue func(node *unstable.Node, table []string, parent int)
	keyValue = func(node *unstable.Node, table []string, parent int) {
		path, _, keyEnd := keys(node)
		value := node.Value()
		it := item{
			path: append(slices.Clone(table), path...), expr: len(e.exprs), parent: parent,
			start: int(node.Raw.Offset), end: int(node.Raw.Offset + node.Raw.Length), kind: value.Kind,
		}
		it.value = keyEnd + bytes.IndexByte(e.data[keyEnd:], '=') + 1
		for e.data[it.value] == ' ' || e.data[it.value] == '\t' {
			it.value++
		}
		index := len(e.items)
		e.items = append(e.items, it)
		switch value.Kind {
		case unstable.String:
			count(value.Raw)
		case unstable.Array:
			for children := value.Children(); children.Next(); {
				child := children.Node()
				switch child.Kind {
				case unstable.Comment:
				case unstable.Array, unstable.InlineTable:
					e.items[index].elements = append(e.items[index].elements, [2]int{-1, -1})
				default:
					count(child.Raw)
					from := int(child.Raw.Offset)
					e.items[index].elements = append(e.items[index].elements, [2]int{from, from + int(child.Raw.Length)})
				}
			}
		case unstable.InlineTable:
			for children := value.Children(); children.Next(); {
				if child := children.Node(); child.Kind == unstable.KeyValue {
					keyValue(child, it.path, index)
				}
			}
		}
	}
	for parser.NextExpression() {
		node := parser.Expression()
		switch node.Kind {
		case unstable.Table, unstable.ArrayTable:
			path, from, to := keys(node)
			section = path
			e.exprs = append(e.exprs, expression{
				header: true, path: path, start: e.lineStart(from), end: e.lineEnd(to), keys: string(e.data[from:to]),
			})
		case unstable.KeyValue:
			index := len(e.items)
			keyValue(node, section, -1)
			it := e.items[index]
			e.exprs = append(e.exprs, expression{path: it.path, start: e.lineStart(it.start), end: e.lineEnd(it.end)})
		}
	}
	e.quote = '"'
	if literal > basic {
		e.quote = '\''
	}
	return parser.Error()
}

// apply makes the changes that turn the table at path from before into after.
func (e *editor) apply(path []string, before, after map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(before)) {
		if _, kept := after[key]; kept {
			continue
		}
		// The last dependency goes like any other: a [dependencies] table stays.
		if table, ok := before[key].(map[string]any); ok && path == nil && key == "dependencies" {
			if err := e.apply([]string{key}, table, nil); err != nil {
				return err
			}
		} else if err := e.remove(join(path, key)); err != nil {
			return err
		}
	}
	for _, key := range slices.Sorted(maps.Keys(after)) {
		old, existed := before[key]
		value := after[key]
		if !existed {
			if err := e.add(join(path, key), value); err != nil {
				return err
			}
			continue
		}
		oldTable, wasTable := old.(map[string]any)
		table, isTable := value.(map[string]any)
		var err error
		switch {
		case wasTable && isTable:
			err = e.apply(join(path, key), oldTable, table)
		case !reflect.DeepEqual(old, value):
			err = e.set(join(path, key), value)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func join(path []string, key ...string) []string {
	return append(slices.Clone(path), key...)
}

func under(path, table []string) bool {
	return len(path) >= len(table) && slices.Equal(path[:len(table)], table)
}

func (e *editor) find(path []string) int {
	return slices.IndexFunc(e.items, func(it item) bool { return slices.Equal(it.path, path) })
}

func (e *editor) header(path []string) int {
	return slices.IndexFunc(e.exprs, func(x expression) bool { return x.header && slices.Equal(x.path, path) })
}

// set replaces the value of a key, or appends to an array that only grew.
func (e *editor) set(path []string, value any) error {
	if err := e.parse(); err != nil {
		return err
	}
	index := e.find(path)
	if index < 0 {
		return fmt.Errorf("%s is not written as a key", strings.Join(path, "."))
	}
	it := e.items[index]
	quote := e.quote
	if c := e.data[it.value]; c == '"' || c == '\'' {
		quote = c
	}
	if values, ok := value.([]any); ok && it.kind == unstable.Array {
		var old map[string]any
		if err := toml.Unmarshal(append([]byte("v = "), e.data[it.value:it.end]...), &old); err != nil {
			return err
		}
		if previous, ok := old["v"].([]any); ok && len(previous) <= len(values) && reflect.DeepEqual(previous, values[:len(previous)]) {
			return e.extend(path, values[len(previous):])
		}
	}
	if (it.kind == unstable.Array || it.kind == unstable.InlineTable) && bytes.ContainsRune(e.data[it.value:it.end], '#') {
		return fmt.Errorf("replacing %s would lose its comments", strings.Join(path, "."))
	}
	text, err := encodeValue(value, quote)
	if err != nil {
		return err
	}
	e.splice(it.value, it.end, text)
	return nil
}

func (e *editor) extend(path []string, values []any) error {
	for _, value := range values {
		if err := e.parse(); err != nil {
			return err
		}
		it := e.items[e.find(path)]
		quote := e.quote
		last := [2]int{-1, -1}
		if len(it.elements) > 0 {
			if last = it.elements[len(it.elements)-1]; last[0] < 0 {
				return fmt.Errorf("cannot append to %s", strings.Join(path, "."))
			}
			if c := e.data[last[0]]; c == '"' || c == '\'' {
				quote = c
			}
		}
		text, err := encodeValue(value, quote)
		if err != nil {
			return err
		}
		e.appendItem(it.value, it.end-1, last[0], last[1], text, "")
	}
	return nil
}

// appendItem adds an element to the array or inline table between the brackets
// at open and close, after the last element at [from, to).
func (e *editor) appendItem(open, close, from, to int, text, pad string) {
	if from < 0 {
		if len(bytes.TrimSpace(e.data[open+1:close])) == 0 {
			e.splice(open+1, close, pad+text+pad)
		} else { // only comments
			at := e.lineStart(close)
			e.splice(at, at, e.indent(close)+"  "+text+e.eol)
		}
		return
	}
	rest := e.data[to:close]
	comma := nextToken(rest)
	trailing := comma >= 0 && rest[comma] == ','
	if !bytes.ContainsRune(rest, '\n') {
		if trailing {
			e.splice(to+comma+1, to+comma+1, " "+text+",")
		} else {
			e.splice(to, to, ", "+text)
		}
		return
	}
	line := to + bytes.IndexByte(e.data[to:], '\n')
	if line > 0 && e.data[line-1] == '\r' {
		line--
	}
	added := e.eol + e.indent(from) + text
	if trailing {
		added += ","
	}
	e.splice(line, line, added)
	if !trailing {
		e.splice(to, to, ",")
	}
}

// nextToken is the offset of the first byte that is not space or comment.
func nextToken(data []byte) int {
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case ' ', '\t', '\r', '\n':
		case '#':
			for i+1 < len(data) && data[i+1] != '\n' {
				i++
			}
		default:
			return i
		}
	}
	return -1
}

// add declares a key or table that the file does not hold, next to what it
// belongs to.
func (e *editor) add(path []string, value any) error {
	if err := e.parse(); err != nil {
		return err
	}
	table, isTable := value.(map[string]any)
	// The file may spell out what the model leaves out, such as an empty table.
	declared := slices.ContainsFunc(e.exprs, func(x expression) bool { return under(x.path, path) }) ||
		slices.ContainsFunc(e.items, func(it item) bool { return under(it.path, path) })
	if isTable && (declared || slices.Equal(path, []string{"dependencies"}) && e.find(path) < 0) {
		for _, key := range slices.Sorted(maps.Keys(table)) {
			if err := e.add(join(path, key), table[key]); err != nil {
				return err
			}
		}
		return nil
	}
	if e.find(path) >= 0 {
		return e.set(path, value)
	}

	parent, key := path[:len(path)-1], path[len(path)-1]
	if index := e.find(parent); index >= 0 && e.items[index].kind == unstable.InlineTable {
		return e.addInline(index, []string{key}, value)
	}
	header := e.header(parent)
	// A table written as dotted keys takes further dotted keys.
	dotted := -1
	for i, it := range e.items {
		x := e.exprs[it.expr]
		section := e.sectionLength(it.expr)
		if it.parent >= 0 {
			section = len(e.items[it.parent].path)
		}
		if header < 0 && !x.header && under(it.path, parent) && section < len(parent) {
			dotted = i
		}
	}
	if dotted >= 0 {
		return e.addDotted(dotted, path, value)
	}
	if header >= 0 {
		// Dependencies listed as inline tables get another one.
		inline := slices.Equal(parent, []string{"dependencies"}) && slices.ContainsFunc(e.items, func(it item) bool {
			return it.parent < 0 && it.kind == unstable.InlineTable && len(it.path) == 2 && it.path[0] == "dependencies"
		})
		if !isTable || inline {
			return e.addLine(header, key, value)
		}
	} else if !isTable {
		return fmt.Errorf("no table to hold %s", strings.Join(path, "."))
	}
	return e.addTable(path, table)
}

// sectionLength is the length of the path of the table that holds expression i.
func (e *editor) sectionLength(i int) int {
	for ; i >= 0; i-- {
		if e.exprs[i].header {
			return len(e.exprs[i].path)
		}
	}
	return 0
}

func (e *editor) addInline(index int, key []string, value any) error {
	table := e.items[index]
	text, err := encodeValue(value, e.quote)
	if err != nil {
		return err
	}
	from, to := -1, -1
	for _, it := range e.items {
		if it.parent == index {
			from, to = it.start, it.end
		}
	}
	e.appendItem(table.value, table.end-1, from, to, encodeKey(key, e.quote)+" = "+text, " ")
	return nil
}

// addDotted writes path as dotted keys beside the item at index.
func (e *editor) addDotted(index int, path []string, value any) error {
	it := e.items[index]
	section := e.sectionLength(it.expr)
	if it.parent >= 0 {
		section = len(e.items[it.parent].path)
	}
	leaves := []struct {
		path  []string
		value any
	}{}
	var walk func([]string, any)
	walk = func(path []string, value any) {
		if table, ok := value.(map[string]any); ok && len(table) > 0 {
			for _, key := range slices.Sorted(maps.Keys(table)) {
				walk(join(path, key), table[key])
			}
			return
		}
		leaves = append(leaves, struct {
			path  []string
			value any
		}{path, value})
	}
	walk(path, value)
	if it.parent >= 0 {
		for _, leaf := range leaves {
			if err := e.parse(); err != nil {
				return err
			}
			if err := e.addInline(it.parent, leaf.path[section:], leaf.value); err != nil {
				return err
			}
		}
		return nil
	}
	var lines strings.Builder
	for _, leaf := range leaves {
		text, err := encodeValue(leaf.value, e.quote)
		if err != nil {
			return err
		}
		lines.WriteString(e.indent(it.start) + encodeKey(leaf.path[section:], e.quote) + " = " + text + e.eol)
	}
	at := e.exprs[it.expr].end
	e.splice(at, at, lines.String())
	return nil
}

// addLine writes a key after the last key of the table at expression header.
func (e *editor) addLine(header int, key string, value any) error {
	text, err := encodeValue(value, e.quote)
	if err != nil {
		return err
	}
	last := header
	for last+1 < len(e.exprs) && !e.exprs[last+1].header {
		last++
	}
	at := e.exprs[last].end
	e.splice(at, at, e.indent(e.exprs[last].start)+encodeKey([]string{key}, e.quote)+" = "+text+e.eol)
	return nil
}

// addTable writes a new table after the tables it is part of or beside, or at
// the end of the file.
func (e *editor) addTable(path []string, table map[string]any) error {
	anchor := -1
	for n := len(path) - 1; n > 0 && anchor < 0; n-- {
		for i, x := range e.exprs {
			if under(x.path, path[:n]) {
				anchor = i
			}
		}
	}
	at, indent := len(e.data), ""
	if anchor >= 0 {
		// A header may only follow the whole of the table before it.
		for anchor+1 < len(e.exprs) && !e.exprs[anchor+1].header {
			anchor++
		}
		at = e.blockEnd(anchor)
		for i := anchor; i >= 0; i-- {
			if e.exprs[i].header {
				indent = e.indent(e.exprs[i].start)
				break
			}
		}
	}
	name := encodeKey(path, e.quote)
	if parent := e.header(path[:len(path)-1]); parent >= 0 && len(path) > 2 {
		name = e.exprs[parent].keys + "." + encodeKey(path[len(path)-1:], e.quote)
	}
	var text strings.Builder
	if err := e.encodeTable(&text, indent, name, table); err != nil {
		return err
	}
	block := text.String()
	if at > 0 && !e.blankBefore(at) {
		block = e.eol + block
	}
	if at < len(e.data) && !e.blankAt(at) {
		block += e.eol
	}
	e.splice(at, at, block)
	return nil
}

// Keys of a new table in the order the documentation writes them.
var keyOrder = []string{"dev", "build", "version", "commit", "asset", "source", "package_path", "keep_replaced", "features", "config", "security"}

func sortedKeys(table map[string]any) []string {
	rank := func(key string) int {
		if i := slices.Index(keyOrder, key); i >= 0 {
			return i
		}
		return len(keyOrder)
	}
	return slices.SortedFunc(maps.Keys(table), func(a, b string) int {
		return cmp.Or(rank(a)-rank(b), strings.Compare(a, b))
	})
}

func (e *editor) encodeTable(out *strings.Builder, indent, name string, table map[string]any) error {
	keys := sortedKeys(table)
	var nested []string
	var lines strings.Builder
	for _, key := range keys {
		if child, ok := table[key].(map[string]any); ok && len(child) > 0 {
			nested = append(nested, key)
			continue
		}
		text, err := encodeValue(table[key], e.quote)
		if err != nil {
			return err
		}
		lines.WriteString(indent + encodeKey([]string{key}, e.quote) + " = " + text + e.eol)
	}
	if lines.Len() > 0 || len(nested) == 0 {
		if out.Len() > 0 {
			out.WriteString(e.eol)
		}
		out.WriteString(indent + "[" + name + "]" + e.eol + lines.String())
	}
	for _, key := range nested {
		child := name + "." + encodeKey([]string{key}, e.quote)
		if err := e.encodeTable(out, indent, child, table[key].(map[string]any)); err != nil {
			return err
		}
	}
	return nil
}

// remove deletes everything declared at or below path. A removed dependency
// takes the comments directly above its lines with it.
func (e *editor) remove(path []string) error {
	dependency := len(path) == 2 && path[0] == "dependencies"
	for removed := false; ; removed = true {
		if err := e.parse(); err != nil {
			return err
		}
		header := -1
		for i, x := range e.exprs {
			if x.header && under(x.path, path) {
				header = i
			}
		}
		if header >= 0 {
			last := header
			for last+1 < len(e.exprs) && !e.exprs[last+1].header {
				last++
			}
			e.cut(e.blockStart(header), e.blockEnd(last))
			continue
		}
		index := -1
		for i, it := range e.items {
			if under(it.path, path) && (it.parent < 0 || !under(e.items[it.parent].path, path)) {
				index = i
			}
		}
		if index < 0 {
			if !removed {
				return fmt.Errorf("%s is not written as a key or table", strings.Join(path, "."))
			}
			return nil
		}
		it := e.items[index]
		switch {
		case it.parent >= 0:
			e.removeInline(it)
		case dependency:
			e.cut(e.blockStart(it.expr), e.blockEnd(it.expr))
		default:
			e.cut(e.exprs[it.expr].start, e.exprs[it.expr].end)
		}
	}
}

func (e *editor) removeInline(it item) {
	from, to := it.start, it.end
	after := to + nextToken(e.data[to:])
	before := len(bytes.TrimRight(e.data[:from], " \t\r\n")) - 1
	if e.data[after] == ',' {
		to = after + 1
		for e.data[to] == ' ' || e.data[to] == '\t' {
			to++
		}
		rest := e.data[to:]
		if len(bytes.TrimSpace(e.data[e.lineStart(from):from])) == 0 && (rest[0] == '\n' || rest[0] == '\r') {
			from, to = e.lineStart(from), e.lineEnd(to)
		}
	} else if e.data[before] == ',' {
		from = before
	}
	e.splice(from, to, "")
}

// cut removes whole lines, and the blank lines that only separated them.
func (e *editor) cut(from, to int) {
	if from == 0 || e.blankBefore(from) {
		for to < len(e.data) && e.blankAt(to) {
			to = e.lineEnd(to)
		}
		if to == len(e.data) {
			for from > 0 && e.blankBefore(from) {
				from = e.lineStart(from - 1)
			}
		}
	}
	e.splice(from, to, "")
}

// blockStart includes the comment lines directly above expression i.
func (e *editor) blockStart(i int) int {
	limit := 0
	if i > 0 {
		limit = e.exprs[i-1].end
	}
	start := e.exprs[i].start
	for start > limit {
		previous := e.lineStart(start - 1)
		if !bytes.HasPrefix(bytes.TrimSpace(e.data[previous:start]), []byte("#")) {
			break
		}
		start = previous
	}
	return start
}

// blockEnd includes the comment lines directly below expression i, unless they
// lead straight into the next one.
func (e *editor) blockEnd(i int) int {
	limit := len(e.data)
	if i+1 < len(e.exprs) {
		limit = e.exprs[i+1].start
	}
	end := e.exprs[i].end
	at := end
	for at < limit && bytes.HasPrefix(bytes.TrimSpace(e.data[at:e.lineEnd(at)]), []byte("#")) {
		at = e.lineEnd(at)
	}
	if at < limit || at == len(e.data) {
		return at
	}
	return end
}

func (e *editor) splice(from, to int, text string) {
	e.data = slices.Concat(e.data[:from], []byte(text), e.data[to:])
}

func (e *editor) lineStart(at int) int { return bytes.LastIndexByte(e.data[:at], '\n') + 1 }

// lineEnd is the offset after the newline that ends the line holding at.
func (e *editor) lineEnd(at int) int {
	if i := bytes.IndexByte(e.data[at:], '\n'); i >= 0 {
		return at + i + 1
	}
	return len(e.data)
}

func (e *editor) indent(at int) string {
	line := e.data[e.lineStart(at):]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

func (e *editor) blankAt(at int) bool { return len(bytes.TrimSpace(e.data[at:e.lineEnd(at)])) == 0 }

func (e *editor) blankBefore(at int) bool { return at > 0 && e.blankAt(e.lineStart(at-1)) }

func encodeKey(path []string, quote byte) string {
	parts := make([]string, len(path))
	for i, part := range path {
		bare := part != "" && strings.Trim(part, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == ""
		if parts[i] = part; !bare {
			parts[i] = encodeString(part, quote)
		}
	}
	return strings.Join(parts, ".")
}

func encodeString(value string, quote byte) string {
	control := func(r rune) bool { return r < 0x20 && r != '\t' || r == 0x7f }
	if quote == '\'' && !strings.ContainsRune(value, '\'') && strings.IndexFunc(value, control) < 0 {
		return "'" + value + "'"
	}
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range value {
		switch {
		case r == '"' || r == '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case r == '\n':
			out.WriteString(`\n`)
		case r == '\r':
			out.WriteString(`\r`)
		case control(r):
			fmt.Fprintf(&out, `\u%04X`, r)
		default:
			out.WriteRune(r)
		}
	}
	out.WriteByte('"')
	return out.String()
}

// encodeValue writes a value on one line.
func encodeValue(value any, quote byte) (string, error) {
	switch value := value.(type) {
	case string:
		return encodeString(value, quote), nil
	case []any:
		parts := make([]string, len(value))
		for i, element := range value {
			var err error
			if parts[i], err = encodeValue(element, quote); err != nil {
				return "", err
			}
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	case map[string]any:
		if len(value) == 0 {
			return "{}", nil
		}
		var parts []string
		for _, key := range sortedKeys(value) {
			text, err := encodeValue(value[key], quote)
			if err != nil {
				return "", err
			}
			parts = append(parts, encodeKey([]string{key}, quote)+" = "+text)
		}
		return "{ " + strings.Join(parts, ", ") + " }", nil
	}
	data, err := toml.Marshal(map[string]any{"v": value})
	if err != nil {
		return "", err
	}
	_, text, ok := strings.Cut(strings.TrimSpace(string(data)), "= ")
	if !ok {
		return "", fmt.Errorf("cannot write a %T value", value)
	}
	return text, nil
}
